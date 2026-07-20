<!--
---
name: Remote MCP server on Azure Functions (Go)
description: Expose Go APIs (HTTP + Blob) as MCP tools on Azure Functions using the official Model Context Protocol Go SDK on the native Go runtime, deployable with `azd up`.
page_type: sample
languages:
- go
- bicep
- azdeveloper
products:
- azure-functions
- azure
urlFragment: functions-quickstart-mcp-go-azd
---
-->

# Remote MCP Server on Azure Functions (Go)

Expose your Go APIs as [Model Context Protocol](https://modelcontextprotocol.io/) (MCP) tools running on Azure Functions. Clone, run locally with `func start`, then `azd up` to deploy to the cloud.

This sample uses the official [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) running on the native Go runtime for Azure Functions (the [`azure-functions-golang-worker`](https://github.com/Azure/azure-functions-golang-worker)). It is **not** based on the Azure Functions MCP extension (which today powers the [`remote-mcp-functions-*`](https://github.com/orgs/Azure-Samples/repositories?q=remote-mcp-functions) samples for .NET, TypeScript, JavaScript, and Python).

## What you get

Three ready-made "tools" an AI agent can call, showing the two shapes most agent tools take in practice:

| Tool | What it does | Why it's here |
|---|---|---|
| `get_weather` | Looks up the current temperature and wind for a city (free [Open-Meteo](https://open-meteo.com/) API, no key). | The "call a public API on the user's behalf" pattern — the shape most first tools take. |
| `save_snippet` | Writes a named text note to Azure Blob Storage. | Gives the agent **durable memory** — anything it saves survives past the current chat. |
| `get_snippet` | Reads a saved note back by name. | The other half of durable memory: recall what was saved earlier or in another session. |

All three are exposed through a single URL (`POST /api/mcp`) using [MCP Streamable HTTP](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports#streamable-http) — the emerging standard for how AI agents talk to remote tools.

## Architecture

At a glance:

| Layer | What it is | What it does here |
|---|---|---|
| **MCP client** | VS Code Copilot, Claude Desktop, Cursor, MCP Inspector, plain `curl` | Sends the agent's tool call as an HTTPS POST |
| **Azure Functions** | Managed serverless host | Handles TLS, auth (function key), scale-out, logging — you don't run or patch a server |
| **Your function app** (this repo) | The Go code you write | Turns each request into a call to `get_weather`, `save_snippet`, or `get_snippet` |
| **Downstream** | Open-Meteo API + Azure Blob Storage | The actual data the tools read/write |

The Functions host runs your app in-process; from the outside it's just one HTTPS endpoint. Logs and traces flow into Application Insights automatically, so you can follow a single agent call end-to-end without extra setup.


## Prerequisites

To run `get_weather` locally you only need:

- [Go 1.24+](https://go.dev/dl/)
- [Azure Functions Core Tools 4.12.0+](https://learn.microsoft.com/azure/azure-functions/functions-run-local) (includes native Go runtime support)

Add these only when you're ready to deploy or exercise the snippet tools:

- [Azure Developer CLI (`azd`)](https://aka.ms/azd) — for `azd up`
- Any one of [Azurite VS Code extension](https://marketplace.visualstudio.com/items?itemName=Azurite.azurite), `npm i -g azurite`, or [Docker](https://www.docker.com/) — for `save_snippet` / `get_snippet` locally

## Run locally in 60 seconds (weather tool only)

No storage, no Docker, no Azure account.

```bash
func start
```

You should see:

```
mcp: [POST] http://localhost:7071/api/mcp
```

Sanity-check with curl:

```bash
curl -s -H 'Content-Type: application/json' \
     -H 'Accept: application/json, text/event-stream' \
     -X POST http://localhost:7071/api/mcp \
     -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

More ready-to-fire requests live in [`test.http`](./test.http) (VS Code REST Client extension).

### Connect from MCP Inspector

```bash
npx @modelcontextprotocol/inspector
```

- **Transport**: Streamable HTTP
- **URL**: `http://localhost:7071/api/mcp`

Click **List Tools**, then **Run Tool** on `get_weather` with `{"city": "Seattle"}`.

### Connect from VS Code (GitHub Copilot Agent mode)

Open [`.vscode/mcp.json`](./.vscode/mcp.json) and click **Start** above the `local-mcp-functionapp` server. Then in Copilot chat (agent mode):

- *"What's the weather in Tokyo?"*

## Also try the snippet tools (optional)

`save_snippet` and `get_snippet` write to Azure Blob Storage. Locally, point them at [Azurite](https://learn.microsoft.com/azure/storage/common/storage-use-azurite), the storage emulator. The storage client is built lazily on first call, so nothing here affects the weather flow — you only need Azurite running when you actually call a snippet tool.

Pick whichever Azurite you already have (in order of least friction):

**VS Code extension** — install [Azurite](https://marketplace.visualstudio.com/items?itemName=Azurite.azurite), then run **Azurite: Start** from the command palette.

**npm** —

```bash
npm install -g azurite
azurite
```

**Docker** —

```bash
docker run -p 10000:10000 -p 10001:10001 -p 10002:10002 \
    mcr.microsoft.com/azure-storage/azurite
```

`local.settings.json` is already wired to `UseDevelopmentStorage=true`, so once Azurite is up, re-run `func start` and try prompts like:

- *"Save this snippet as `hello`: `package main` ..."*
- *"Fetch snippet `hello` and paste it in a new file."*

## Deploy to Azure

```bash
azd auth login   # required — see note below
azd up
```

> Log in *before* `azd up`. `azd` reads your identity into `AZURE_PRINCIPAL_ID`, which Bicep uses to grant you `Storage Blob Data Owner` on the deployment storage account. Skipping this yields a cryptic 36-char-GUID validation error.

### What `azd up` provisions

| Resource | Purpose |
|---|---|
| Flex Consumption function app (Linux, Go) | Hosts the MCP server |
| Storage account (2 containers) | App package + `snippets` blobs |
| User-assigned managed identity | `Storage Blob Data Owner` on the storage account — no secrets |
| Application Insights + Log Analytics | Logs, traces, metrics |
| VNet + private endpoints *(optional)* | Set `azd env set VNET_ENABLED true` before `azd up` |

App settings `SNIPPETS_STORAGE_ACCOUNT_URL` and `AZURE_CLIENT_ID` are injected so `snippets.go` uses `DefaultAzureCredential` — no connection strings.

### Verify the deployment

`azd up` prints the function app URL when it finishes, e.g.
`https://func-api-abcd1234.azurewebsites.net/`. The MCP endpoint is
already exposed as an `azd` output — read both it and the resource group
straight from the `azd` env:

```bash
azd env get-value MCP_ENDPOINT_URL      # https://<app>.azurewebsites.net/api/mcp
azd env get-value SERVICE_API_NAME      # <app>
azd env get-value AZURE_RESOURCE_GROUP  # <rg>
```

Grab the default host key (the MCP endpoint requires it) — pick your shell:

**bash / zsh**
```bash
az functionapp keys list \
  --resource-group "$(azd env get-value AZURE_RESOURCE_GROUP)" \
  --name "$(azd env get-value SERVICE_API_NAME)" \
  --query functionKeys.default \
  --output tsv
```

**PowerShell**
```powershell
az functionapp keys list `
  --resource-group (azd env get-value AZURE_RESOURCE_GROUP) `
  --name (azd env get-value SERVICE_API_NAME) `
  --query functionKeys.default `
  --output tsv
```

Then call `tools/list` — you should see all three tools come back:

**bash / zsh**
```bash
KEY="<paste the key from above>"
URL="$(azd env get-value MCP_ENDPOINT_URL)"

curl -sS -H 'Content-Type: application/json' \
     -H 'Accept: application/json, text/event-stream' \
     -H "x-functions-key: $KEY" \
     -X POST "$URL" \
     -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

**PowerShell** (use `curl.exe` — the bare `curl` alias in PowerShell is `Invoke-WebRequest` and takes different flags)
```powershell
$KEY = "<paste the key from above>"
$URL = azd env get-value MCP_ENDPOINT_URL

curl.exe -sS -H 'Content-Type: application/json' `
      -H 'Accept: application/json, text/event-stream' `
      -H "x-functions-key: $KEY" `
      -X POST $URL `
      -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

A healthy response is a JSON payload (or SSE frame) listing `get_weather`,
`save_snippet`, and `get_snippet`. If you get a 401 the key is wrong;
if you get a 404 double-check the URL includes `/api/mcp`.

### Connect from VS Code

Open [`.vscode/mcp.json`](./.vscode/mcp.json), click **Start** on
`remote-mcp-functionapp`, and paste the app name + host key when prompted.
Then in Copilot chat (agent mode) try: *"What's the weather in Tokyo?"*

### Common tasks

| Task | Command |
|---|---|
| Deploy from CI (service principal) | `azd env set AZURE_PRINCIPAL_ID "<sp-object-id>"`<br>`azd env set AZURE_PRINCIPAL_TYPE "ServicePrincipal"` |
| Tear everything down | `azd down --purge` |

`--purge` permanently removes soft-deleted resources (App Insights, Key Vault-style) that would otherwise linger 7-90 days and block name reuse. Always pass it for a quickstart.

## How the code fits together

- [`main.go`](./main.go) — builds the `mcp.Server`, wraps it in `mcp.NewStreamableHTTPHandler` (stateless), and registers a single Azure Functions HTTP trigger named `mcp`.
- [`weather.go`](./weather.go) — the `get_weather` tool. Pure `net/http` calls to Open-Meteo; useful reference for wrapping *any* Go HTTP client as an MCP tool.
- [`snippets.go`](./snippets.go) — the `save_snippet` / `get_snippet` tools. Uses `azblob` with either a connection string (local dev) or `DefaultAzureCredential` (Azure).

Adding a new tool is a two-liner in [`main.go`](./main.go):

```go
mcp.AddTool(server, &mcp.Tool{
    Name:        "my_tool",
    Description: "What it does",
}, myToolHandler)
```

## Design notes

Three decisions worth understanding before you fork this sample:

| Decision | What it means | Trade-off |
|---|---|---|
| **Stateless MCP transport** | Every agent call is one self-contained request/response. No sessions, no long-lived streams. | Scales cheaply and predictably on Functions. Skip this sample if you need MCP "sampling," "roots," or push notifications — host on Azure Container Apps instead. |
| **Function-key auth** | Callers present a shared secret (`x-functions-key`). Good for demos and internal tools. | Fine for a quickstart; **not** how you'd ship to end users. Put [App Service Auth](https://learn.microsoft.com/azure/app-service/overview-authentication-authorization) or [API Management](https://learn.microsoft.com/azure/api-management/secure-mcp-servers) in front for production, or use the MCP Go SDK's built-in OAuth. |
| **Managed identity, no secrets** | The deployed app talks to Azure Storage using its own Azure identity — no connection strings, nothing to rotate. | You inherit Azure RBAC as your authorization model. Zero secret sprawl; a small amount of Bicep to grant roles. |

**Observability comes for free.** Logs from the app show up in Application Insights automatically, already tagged with the invocation ID, function name, and trigger type — so you can trace a single agent call end-to-end without extra plumbing. Distributed tracing (spans across the agent → Functions → downstream services) is one import away via the `otelfunc` middleware.

## Related samples

- [`Azure-Samples/remote-mcp-functions-dotnet`](https://github.com/Azure-Samples/remote-mcp-functions-dotnet)
- [`Azure-Samples/remote-mcp-functions-typescript`](https://github.com/Azure-Samples/remote-mcp-functions-typescript)
- [`Azure-Samples/remote-mcp-functions-javascript`](https://github.com/Azure-Samples/remote-mcp-functions-javascript)
- [`Azure-Samples/remote-mcp-functions-python`](https://github.com/Azure-Samples/remote-mcp-functions-python)
- [`Azure-Samples/functions-quickstart-go-azd`](https://github.com/Azure-Samples/functions-quickstart-go-azd) — plain HTTP Go quickstart (no MCP)

## License

MIT.

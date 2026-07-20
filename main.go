// Package main is the entry point for the sample. It boots an Azure Functions
// Go app that acts as a Model Context Protocol (MCP) server — i.e. a service
// that AI agents (Copilot, Claude, custom orchestrators, etc.) can call to
// invoke tools on your behalf.
//
// Three tools are exposed to show the two common shapes of "AI tool":
//
//   - get_weather  — a wrapper around a public HTTP API (Open-Meteo).
//                    Demonstrates "tool as a live data lookup."
//   - save_snippet — writes a short text note to Azure Blob Storage.
//   - get_snippet  — reads it back by name.
//                    Together these demonstrate "tool as durable memory
//                    for the agent."
//
// The server talks to clients over HTTPS using MCP's "Streamable HTTP"
// transport. We deliberately run it in stateless mode: every agent call
// arrives as one HTTP request and gets one HTTP response — no sticky
// sessions, no long-lived streams, no per-user state kept in memory.
// That matches how Azure Functions scales (instances come and go, requests
// land on whichever one is warm) and keeps the sample cheap to run.
package main

import (
	"log/slog"
	"net/http"

	"github.com/azure/azure-functions-golang-worker/sdk"
	"github.com/azure/azure-functions-golang-worker/worker"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	app := sdk.FunctionApp()

	mcpServer := newMCPServer()

	// The MCP SDK gives us one HTTP handler that speaks the full MCP
	// protocol on behalf of all our tools. We hand it to Azure Functions
	// as if it were any other web handler — the Functions host takes care
	// of TLS, scaling, and access control.
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return mcpServer },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)

	// Publish the endpoint at POST /api/mcp. "function"-level auth means
	// callers (the AI agent, or a test tool like MCP Inspector) must
	// present a function key — a simple shared secret Azure generates for
	// us. Good enough for a quickstart; production deployments would
	// typically front this with API Management or Entra ID auth.
	app.HTTP(
		"mcp",
		handler.ServeHTTP,
		sdk.WithMethods("POST"),
		sdk.WithAuth("function"),
	)

	worker.Start(app)
}

// newMCPServer builds the MCP server and registers every tool the sample
// exposes. It is intentionally pure setup (no network calls, no globals
// touched) so that tests and other tools can construct the same server
// without needing the full Azure Functions runtime running.
func newMCPServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "functions-quickstart-mcp-go-azd",
		Version: "0.1.0",
	}, nil)

	// Each AddTool call is what an AI agent will see in the tool picker.
	// The Name is the identifier the model uses when it decides to call
	// the tool; the Description is the natural-language hint the model
	// reads to decide *whether* to call it — treat these like product
	// copy, not just code labels.
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_weather",
		Description: "Return the current temperature and wind for a city using the free Open-Meteo API.",
	}, getWeather)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "save_snippet",
		Description: "Save a named text snippet to Azure Blob Storage. Overwrites any existing snippet with the same name.",
	}, saveSnippet)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_snippet",
		Description: "Retrieve a previously saved text snippet by name from Azure Blob Storage.",
	}, getSnippet)

	slog.Info("MCP server initialized", "tools", []string{"get_weather", "save_snippet", "get_snippet"})
	return server
}


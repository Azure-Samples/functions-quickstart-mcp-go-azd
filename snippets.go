package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/bloberror"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// snippetNamePattern keeps snippet names tame — letters, digits, and a
// handful of punctuation. This isn't a security boundary; it's about
// keeping names safe to embed in URLs and file paths without surprises,
// so the demo behaves predictably.
var snippetNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// maxSnippetBytes is a deliberately small cap for the demo. It keeps
// storage costs negligible and prevents someone from accidentally (or
// mischievously) uploading megabytes through an AI agent.
const maxSnippetBytes = 64 * 1024

// The Azure Blob Storage client is expensive to build (it reads config,
// resolves managed-identity credentials, etc.), so we build it once on
// the first tool call and reuse it for every call after that.
var (
	snippetClientOnce sync.Once
	snippetClient     *azblob.Client
	snippetClientErr  error
)

// SaveSnippetInput describes what the agent needs to send to save a
// snippet. The `jsonschema` text is what the AI model reads to decide
// what to pass in — treat it like a short product hint.
type SaveSnippetInput struct {
	Name    string `json:"name" jsonschema:"Snippet identifier. Allowed: letters, digits, '.', '_', '-' (1-64 chars)."`
	Content string `json:"content" jsonschema:"Snippet text content (UTF-8, up to 64 KiB)."`
}

// SaveSnippetOutput tells the agent (and the human watching) what
// actually got saved and where. Returning the blob URL makes it easy to
// verify the write from the Azure portal or a local storage explorer.
type SaveSnippetOutput struct {
	Name    string `json:"name"`
	Bytes   int    `json:"bytes"`
	BlobURL string `json:"blob_url"`
}

// GetSnippetInput is the fetch-side counterpart of SaveSnippetInput —
// the agent only needs the snippet's name.
type GetSnippetInput struct {
	Name string `json:"name" jsonschema:"Snippet identifier used with save_snippet."`
}

// GetSnippetOutput is the previously-saved text, returned verbatim.
type GetSnippetOutput struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Bytes   int    `json:"bytes"`
}

// saveSnippet is the behaviour behind the `save_snippet` tool.
func saveSnippet(ctx context.Context, _ *mcp.CallToolRequest, in SaveSnippetInput) (
	*mcp.CallToolResult, SaveSnippetOutput, error,
) {
	if err := validateSnippetName(in.Name); err != nil {
		return nil, SaveSnippetOutput{}, err
	}
	if len(in.Content) == 0 {
		return nil, SaveSnippetOutput{}, errors.New("'content' must not be empty")
	}
	if len(in.Content) > maxSnippetBytes {
		return nil, SaveSnippetOutput{}, fmt.Errorf(
			"'content' exceeds max size (%d bytes > %d)", len(in.Content), maxSnippetBytes)
	}

	client, container, err := getSnippetClient()
	if err != nil {
		return nil, SaveSnippetOutput{}, err
	}

	body := bytes.NewReader([]byte(in.Content))
	if _, err := client.UploadStream(ctx, container, in.Name, body, nil); err != nil {
		return nil, SaveSnippetOutput{}, fmt.Errorf("uploading snippet: %w", err)
	}

	blobURL := client.ServiceClient().NewContainerClient(container).NewBlobClient(in.Name).URL()
	out := SaveSnippetOutput{Name: in.Name, Bytes: len(in.Content), BlobURL: blobURL}

	slog.InfoContext(ctx, "save_snippet ok", "name", in.Name, "bytes", out.Bytes)
	return nil, out, nil
}

// getSnippet is the behaviour behind the `get_snippet` tool.
func getSnippet(ctx context.Context, _ *mcp.CallToolRequest, in GetSnippetInput) (
	*mcp.CallToolResult, GetSnippetOutput, error,
) {
	if err := validateSnippetName(in.Name); err != nil {
		return nil, GetSnippetOutput{}, err
	}

	client, container, err := getSnippetClient()
	if err != nil {
		return nil, GetSnippetOutput{}, err
	}

	resp, err := client.DownloadStream(ctx, container, in.Name, nil)
	if err != nil {
		if bloberror.HasCode(err, bloberror.BlobNotFound) {
			return nil, GetSnippetOutput{}, fmt.Errorf("snippet %q not found", in.Name)
		}
		return nil, GetSnippetOutput{}, fmt.Errorf("downloading snippet: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSnippetBytes+1))
	if err != nil {
		return nil, GetSnippetOutput{}, fmt.Errorf("reading snippet body: %w", err)
	}
	if len(data) > maxSnippetBytes {
		return nil, GetSnippetOutput{}, fmt.Errorf("stored snippet exceeds max size")
	}

	out := GetSnippetOutput{Name: in.Name, Content: string(data), Bytes: len(data)}
	slog.InfoContext(ctx, "get_snippet ok", "name", in.Name, "bytes", out.Bytes)
	return nil, out, nil
}

func validateSnippetName(name string) error {
	if !snippetNamePattern.MatchString(name) {
		return fmt.Errorf("invalid snippet name %q: must match %s", name, snippetNamePattern)
	}
	return nil
}

// getSnippetClient decides how the sample talks to Azure Blob Storage
// and returns a ready-to-use client. It supports two setups so the same
// code works both on a laptop and in the cloud:
//
//   - Local development: point at Azurite (the local storage emulator)
//     using a connection string. Zero cloud dependencies, no login.
//   - Deployed in Azure: use the app's managed identity — a passwordless
//     credential Azure provides automatically. No secrets in code, no
//     connection strings to rotate.
//
// The pattern here (env var switches which path we take) is a common way
// to keep "runs on my machine" and "runs in production" using the same
// binary.
func getSnippetClient() (*azblob.Client, string, error) {
	snippetClientOnce.Do(func() {
		container := os.Getenv("SNIPPETS_CONTAINER")
		if container == "" {
			container = "snippets"
		}

		if cs := os.Getenv("SNIPPETS_STORAGE_CONNECTION"); cs != "" {
			snippetClient, snippetClientErr = azblob.NewClientFromConnectionString(cs, nil)
			slog.Info("snippet storage: connection string mode", "container", container)
			return
		}

		accountURL := os.Getenv("SNIPPETS_STORAGE_ACCOUNT_URL")
		if accountURL == "" {
			snippetClientErr = errors.New(
				"snippet storage not configured: set either SNIPPETS_STORAGE_CONNECTION (for Azurite) or SNIPPETS_STORAGE_ACCOUNT_URL (for Azure)")
			return
		}

		var cred azcore.TokenCredential
		cred, snippetClientErr = azidentity.NewDefaultAzureCredential(nil)
		if snippetClientErr != nil {
			return
		}
		snippetClient, snippetClientErr = azblob.NewClient(accountURL, cred, nil)
		slog.Info("snippet storage: managed identity mode",
			"account_url", accountURL, "container", container)
	})

	if snippetClientErr != nil {
		return nil, "", snippetClientErr
	}
	container := os.Getenv("SNIPPETS_CONTAINER")
	if container == "" {
		container = "snippets"
	}
	return snippetClient, container, nil
}

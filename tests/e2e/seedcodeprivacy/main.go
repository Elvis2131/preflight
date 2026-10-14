// Command seedcodeprivacy writes two sent-code runs into a throwaway sessions database for the
// browser e2e suite (PC-170): one run that sent scrubbed snippets and one that was refused.
// Only P2's gate ever writes runs in the product, so the suite seeds the store directly.
//
//	go run ./tests/e2e/seedcodeprivacy <sessions.db>
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"preflight/codeprivacy"
	"preflight/server"
)

// SessionID is the session the spec pins in the browser.
const SessionID = "e2e-code-privacy-session"

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: seedcodeprivacy <sessions.db>")
		os.Exit(2)
	}
	store, err := server.OpenStore(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	t0 := time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)
	runs := []codeprivacy.SentRun{
		{RunID: "run-sent", SessionID: SessionID, Provider: codeprivacy.ProviderNVIDIA, Destination: "https://stub.invalid/v1", StartedAt: t0,
			Snippets: []codeprivacy.SentSnippet{
				{Seq: 1, Path: "service/db.go", StartLine: 9, EndLine: 11, Purpose: "how the database connection is configured",
					Content:    "const DB_PASSWORD = \"[redacted]\"\ndsn := \"postgres://payments:[redacted]@db.internal:5432/payments\"",
					Redactions: map[string]int{"password": 1, "connection_string": 1}},
				{Seq: 2, Path: "service/client.go", StartLine: 5, EndLine: 8, Purpose: "outbound HTTP call setup and timeout",
					Content: "return http.DefaultClient.Do(req) // no timeout set"},
			}},
		{RunID: "run-refused", SessionID: SessionID, Provider: codeprivacy.ProviderNVIDIA, Destination: "https://stub.invalid/v1", StartedAt: t0.Add(time.Hour),
			Snippets: []codeprivacy.SentSnippet{}, Error: &codeprivacy.SendError{Code: codeprivacy.CodeConsentRequired, Detail: "code analysis is off for this project"}},
	}
	for _, r := range runs {
		if err := store.SaveRun(context.Background(), r); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

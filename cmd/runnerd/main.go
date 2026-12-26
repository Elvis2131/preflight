// Command runnerd is P3, the experiment runner (CLAUDE.md §7): long-lived, credentialed.
// validate/ Rung 1 + Rung 3. THE ONLY PROCESS THAT EVER HOLDS CREDENTIALS.
//
// Besides the Floci connection test (PC-181) it serves the local-run service (PC-173): the
// environments, app builds and app containers of the local lab. Everything it starts it also removes.
//
// Stub: proves the process boundary. Real credential handling and the validation-ladder
// harness land in validate/ (PC-24, PC-25). Nothing here reads a credential yet — the
// point of standing up the binary now is that the boundary is structural before there is
// anything inside it worth protecting, per PC-10's Card.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"preflight/cmd/runnerd/internal/candidatefetch"
	"preflight/cmd/runnerd/internal/pricingfetch"
	"preflight/cmd/runnerd/internal/rung3"
	"preflight/pricing"
	"preflight/validate/locallab"
	"preflight/validate/pipeline"
)

// runFetchPricing is PC-116/ADR-006's one-shot pricing-snapshot fetch subcommand: a
// cron-invoked, exit-when-done job (`runnerd -fetch-pricing -pricing-db path.db`),
// not part of the long-running experiment-runner main loop below — the same "outside
// the assessment path, own cadence" property a fourth process would have, without
// adding one (ADR-006 §2's own rejected-alternative reasoning).
func runFetchPricing(dbPath, region string) {
	store, err := pricing.OpenStore(dbPath)
	if err != nil {
		log.Fatalf("runnerd -fetch-pricing: open pricing store: %v", err)
	}
	defer store.Close()

	services := []string{"AWSELB", "AWSDataTransfer", "AmazonS3", "AmazonElastiCache", "AmazonRDS", "AmazonEC2"}
	// AWSDataTransfer carries internet egress + cross-AZ rates (PC-132, ~1.5MB/region).
	// AmazonEC2 is fetched but ONLY its NAT Gateway product family is stored (ADR-006
	// amendment, 2026-10-02): the ~441-481MB offer is streamed and everything else is dropped as
	// it is read — pricingfetch.productFamilyFilters. Every other EC2 row stays out of scope.

	client := pricingfetch.Client{Silence: time.Minute}
	snapshotID := time.Now().UTC().Format("20060102T150405Z")
	snap, err := pricingfetch.FetchSnapshot(client, snapshotID, services, region)
	if err != nil {
		log.Fatalf("runnerd -fetch-pricing: %v", err)
	}
	if err := store.PutSnapshot(snap); err != nil {
		log.Fatalf("runnerd -fetch-pricing: store snapshot: %v", err)
	}
	log.Printf("runnerd -fetch-pricing: stored snapshot %s (%d entries) into %s", snap.ID, len(snap.Entries), dbPath)
}

// runFetchCandidates looks in public AWS repositories for connections the service records do not have yet, and
// writes a reading list for a person (ADR-011). Like -fetch-pricing it runs once, by hand or on a schedule, and ends.
func runFetchCandidates() {
	c, err := candidatefetch.Fetch(&http.Client{Timeout: 5 * time.Minute}, ".")
	if err != nil {
		log.Fatalf("runnerd -fetch-candidates: %v", err)
	}
	if err := c.Write("."); err != nil {
		log.Fatalf("runnerd -fetch-candidates: %v", err)
	}
	for _, found := range c.Connections {
		if found.Contradicts() {
			log.Printf("runnerd -fetch-candidates: read this one first: %q names %q and %q together, and the records say %s", found.SeenIn, found.One, found.Other, found.AnswerNow)
		}
	}
	log.Printf("runnerd -fetch-candidates: %d connections and %d services to read about, in providers/aws/candidates", len(c.Connections), len(c.Services))
}

// runRung3 is PC-25: one real, ephemeral experiment. It refuses to start without an explicitly named
// sandbox account and a budget alert in it, and it always destroys what it created. Credentials are
// whatever this process inherited (AWS_* environment or profile); nothing here reads or prints them.
func runRung3(account, region, tfDir, predictions, out string, window time.Duration) {
	runID := "r3-" + time.Now().UTC().Format("20060102t150405")
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	res, err := rung3.Run(ctx, rung3.Config{
		Account: account, Region: region, TerraformDir: tfDir, PredictionsPath: predictions, RunID: runID,
		FaultWindow: window, Log: func(f string, a ...any) { log.Printf("runnerd -rung3: "+f, a...) },
	})
	if res.RunID != "" {
		b, _ := json.MarshalIndent(res, "", "  ")
		if werr := os.WriteFile(out, append(b, '\n'), 0o644); werr != nil {
			log.Printf("runnerd -rung3: could not write %s: %v", out, werr)
		} else {
			log.Printf("runnerd -rung3: result written to %s", out)
		}
		for _, c := range res.Comparison {
			log.Printf("runnerd -rung3: %s %s: %s", c.ID, c.Verdict, c.Evidence)
		}
		log.Printf("runnerd -rung3: cleanup clean=%v", res.Cleanup.Clean)
	}
	if err != nil {
		log.Fatalf("runnerd -rung3: %v", err)
	}
}

func main() {
	fetchPricing := flag.Bool("fetch-pricing", false, "fetch one real AWS pricing snapshot and store it, then exit (PC-116/ADR-006)")
	pricingDB := flag.String("pricing-db", "pricing.db", "path to the pricing SQLite store")
	pricingRegion := flag.String("pricing-region", "us-east-1", "AWS region to fetch pricing for")
	fetchCandidates := flag.Bool("fetch-candidates", false, "write providers/aws/candidates, a list of connections and services to read about, then exit (ADR-011); run it from the top folder of the repository")
	rung3Run := flag.Bool("rung3", false, "run one real ephemeral AWS experiment (apply, EC2 stop-instances fault, capture, destroy), then exit (PC-25)")
	rung3Account := flag.String("rung3-account", "", "REQUIRED with -rung3: the sandbox AWS account ID; the run refuses if the credentials resolve to any other")
	rung3Region := flag.String("rung3-region", "eu-north-1", "AWS region for the Rung 3 experiment (eu-north-1: the only region this account's organisation policy allows)")
	rung3Dir := flag.String("rung3-terraform", "validate/rung3/terraform", "the experiment's Terraform directory")
	rung3Pred := flag.String("rung3-predictions", "validate/rung3/predictions.json", "the predictions committed before the run")
	rung3Out := flag.String("rung3-out", "validate/rung3/result.json", "where to write the observed result")
	rung3Window := flag.Duration("rung3-window", 150*time.Second, "how long to observe after the fault starts")
	flag.Parse()

	if *rung3Run {
		runRung3(*rung3Account, *rung3Region, *rung3Dir, *rung3Pred, *rung3Out, *rung3Window)
		return
	}

	if *fetchPricing {
		runFetchPricing(*pricingDB, *pricingRegion)
		return
	}

	if *fetchCandidates {
		runFetchCandidates()
		return
	}

	// PC-181: the one HTTP surface P3 has, for the Settings screen's "Test connection". Loopback
	// only; it holds no credentials and runs only the Floci identity checks (validate/locallab.CheckFloci).
	port := os.Getenv("PREFLIGHT_RUNNERD_PORT")
	if port == "" {
		port = "8097"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "runnerd (P3): ok") })
	mux.Handle("/v1/floci/check", locallab.NewCheckHandler(nil))
	// PC-173: the local-run service. P1 submits designs here and reads back one ordered event log;
	// P3 owns every Docker, OpenTofu and Floci action (ADR-007 section 6).
	// Pushing an export to a local repository path is for tests only (PC-177); the product pushes to https and ssh remotes.
	localRuns := &pipeline.Service{AllowFileRemotes: os.Getenv("PREFLIGHT_EXPORT_ALLOW_FILE_REMOTES") == "1"}
	mux.Handle("/v1/local/", localRuns.Handler())
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("runnerd (P3) listening on 127.0.0.1:%s (loopback only)", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("runnerd: %v", err)
		}
	}()

	log.Println("runnerd (P3) started — experiment runner")
	log.Println("runnerd (P3): the only process permitted to hold cloud credentials (ADR-003)")
	log.Println("runnerd (P3): stub — validate/ Rung 1/3 harness not wired up yet (see PC-24, PC-25)")

	// A real long-lived process, not select{} — select{} with no other goroutine
	// is a guaranteed Go runtime deadlock panic, not a graceful indefinite block.
	sig := endSignals()
	<-sig
	shutDown(srv, localRuns, sig)
}

// endSignals receives what asks this process to end. SIGHUP is what closing its terminal window sends.
func endSignals() chan os.Signal {
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	return sig
}

// closer is what has to be removed from this computer before the process ends.
type closer interface{ Close(context.Context) error }

// cleanUpTime is how long the environments may take to be removed. It is not the time the open requests get: assessd
// always has one open that waits for news, and it would use all of it up.
const cleanUpTime = 2 * time.Minute

// shutDown removes every environment this process started, and then closes srv. A second signal ends it at once.
func shutDown(srv *http.Server, runs closer, again <-chan os.Signal) {
	log.Println("runnerd (P3): shutting down, and removing the local environments (press Ctrl-C again to leave them)")
	ctx, cancel := context.WithTimeout(context.Background(), cleanUpTime)
	defer cancel()
	removed := make(chan error, 1)
	go func() { removed <- runs.Close(ctx) }()
	for wait := true; wait; {
		select {
		case err := <-removed:
			if err != nil {
				log.Printf("runnerd (P3): removing the local environments did not end well (%v); `docker ps` shows whether anything named preflight- is left", err)
			}
			wait = false
		case s := <-again:
			if s == syscall.SIGHUP { // a closed terminal window can send it twice, and nobody pressed anything
				continue
			}
			cancel() // this ends the tools that are at work
			select {
			case <-removed:
			case <-time.After(time.Second):
			}
			_ = srv.Close()
			return
		}
	}
	sctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if srv.Shutdown(sctx) != nil {
		_ = srv.Close()
	}
}

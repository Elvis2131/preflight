# Contributing to Preflight

Thanks for helping. Bug reports, corrections to what Preflight says about a cloud service, and pull requests are all welcome.

## Report a problem

[Open an issue](https://github.com/Elvis2131/preflight/issues) with what you drew or sent in, what Preflight said, and what you expected. A design saved with **Save as file** in the project menu helps most. Remove anything private first.

If an answer about AWS or Azure is wrong, add a link to the provider's page that shows it.

## Set up

Follow the [quick start](README.md#quick-start). [Working on the code](docs/DEVELOPMENT.md) explains the folders and each part.

## Check your change

```bash
go test ./...
go vet ./...
gofmt -l .                  # should print nothing
golangci-lint run

cd canvas
npm run build
npm run lint
npm test
npm run e2e                 # browser tests; those that need Docker are left out without it
```

Run one browser test with `E2E_ONLY=42 npm run e2e`. The browser tests need Chromium once: `npx playwright install chromium`.

## Rules that don't bend

| | |
|---|---|
| **The engine is pure** | Nothing in `core/` reads files, the network, the clock or random numbers, or names a cloud provider. |
| **Every value says where it comes from** | Stated, derived, assumed, observed, or written by a language model. |
| **A language model explains, never decides** | It can't change a finding. |
| **Unknown is not a pass or a fail** | What can't be told is `not_assessable`. |
| **A local emulator proves wiring, not performance** | Its results never count as performance or resilience. |

Two more that come up often:

- **Facts about a cloud service need a source.** Add them as data in `providers/`, with a quote from the provider's own documentation, its address and the date you read it. See [providers/README.md](providers/README.md).
- **Some decisions are settled.** Read the [decision records](docs/adr/README.md) before you propose a new language, database or service. To change one, write a new record.

## Pull requests

1. Keep it to one change, with a test that fails without it.
2. If you change a schema in `contracts/`, add to it rather than break it, raise its version and write a line in [the changelog](contracts/CHANGELOG.md).
3. Say what you checked, and what you couldn't.

GitHub runs all of the checks above, including the browser tests that need Docker.

What you contribute is licensed under the [Apache License 2.0](LICENSE), like the rest of the project.

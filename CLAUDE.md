# Tiger CLI

## Overview

Tiger CLI is a Go command-line interface for managing Tiger Cloud database services, built on Cobra and Viper. The same binary also runs Tiger MCP (`tiger mcp start`), a Model Context Protocol server that exposes service management and database operations as tools for AI assistants. CLI commands and MCP tools share their business logic through `internal/common`.

## Naming

Use the official product names in all user-facing text (documentation, code comments, CLI output, error messages):

- Company: **Tiger Data** (two words, with space)
- Cloud platform: **Tiger Cloud** (never "TigerData Cloud" or "TigerData Cloud Platform")
- CLI tool: **Tiger CLI**
- MCP server: **Tiger MCP**
- API: **Tiger Cloud API** (never "TigerData API")

## Repository Structure

- **`cmd/`** - Binary entry points.
  - **`cmd/tiger/`** - The main CLI binary. Sets up signal handling (SIGINT/SIGTERM cancel the command context), delegates to `cmd.Execute()`, and maps a `common.ExitCodeError` found anywhere in the returned error chain to the process exit code.
  - **`cmd/generate-docs/`** - Renders the CLI reference in `docs/cli/` from the command tree. Runs under `go generate` (see [CLI Reference Docs](#cli-reference-docs)).
- **`internal/`** - All core application logic (non-public Go packages).
  - **`internal/cmd/`** - Cobra command implementations for all CLI commands (auth, project, service, db, config, mcp, skills, feedback, version, upgrade, completion). Each command lives in its own file, named to match the command in snake_case (see [Command Architecture](#command-architecture)). `root.go` holds the root command, global flags, and command tree construction; files ending in `_helper.go` contain cross-group helpers rather than commands.
  - **`internal/api/`** - API client layer. Includes the OpenAPI-generated REST client (`client.go`, `types.go`), the shared HTTP client (`client_util.go`), and a generated mock of the client interface for testing (`mocks/`). **Never edit the generated files by hand** — see [Code Generation](#code-generation).
  - **`internal/config/`** - Configuration management. Handles config file loading (via Viper), the `Config` struct and its write helpers, and credential storage (keyring with a file fallback in the config directory).
  - **`internal/common/`** - Shared business logic used by both CLI commands and MCP tools: the per-invocation `App` (config + API client), database password generation and storage (keyring, pgpass), wait/polling operations and the spinner, connection detail helpers (including read replicas), service readiness checks, query execution, log fetching, and error handling with exit codes.
  - **`internal/mcp/`** - The Model Context Protocol (MCP) server. Each MCP tool lives in its own file, named to match the tool (see [MCP Server](#mcp-server)). `server.go` holds server initialization, tool registration, and lifecycle management; `proxy.go` forwards tools from a remote documentation MCP server; `capabilities.go` backs `mcp list`/`mcp get`.
  - **`internal/analytics/`** - Usage analytics tracking with sensitive-data redaction.
  - **`internal/util/`** - Small general-purpose utilities with minimal dependencies: formatting, validation, context-aware stdin reading, JSON/YAML serialization, terminal detection.
  - **`internal/version/`** - Version checking and update notifications.
  - **`internal/testutil/`** - The baseline every package's tests run from (`testutil.Main`, called by each `TestMain`). Only `_test.go` files import it, so it never reaches the binary.
- **`pkg/`** - Public Go packages. Contains `mcpinstall`, an API for installing MCP server configurations into AI coding assistants and editors, exposed as thin aliases over the `mcp install` logic in `internal/cmd`. Changes to install behavior are part of this package's public surface.
- **`docs/`** - Documentation. `development.md` is the development guide (building from source, testing, contributing).
  - **`docs/cli/`** - The generated CLI reference, one Markdown file per command. Never edited by hand (see [CLI Reference Docs](#cli-reference-docs)).
- **`scripts/`** - Build and installation scripts (`install.sh`, `install.ps1`, completions generation) and the integration test runner (`test-integration.sh`).
- **`openapi.yaml`** - OpenAPI spec for the Tiger Cloud API, from which the API client is generated. It is a verbatim copy synced from the API's own spec and is never edited here (see [Code Generation](#code-generation)).
- **`.github/`** - GitHub Actions CI/CD workflows for testing (`test.yml`) and releases (`release-tag.yml` and `release.yml`; see [Releases](#releases)).
- **`.goreleaser.yaml`** - GoReleaser configuration for building and publishing releases.
- **`Dockerfile`** - The container image published to `ghcr.io/timescale/tiger-cli`, which defaults to running `tiger mcp start`.
- **`docker-compose.yaml`** - Builds and runs that image locally.
- **`server-template.json`** - MCP registry manifest template. The release workflow substitutes the version into it to produce `server.json` and publishes that to the MCP registry.

## Build & Test

```bash
go install ./...   # build and install the tiger binary
go test ./...      # run all tests (integration tests skip unless TIGER_INTEGRATION is set)
go generate ./...  # regenerate the API client, mocks, and the CLI reference docs
```

You can also run without installing via `go run ./cmd/tiger --help`.

Before committing, run `go tool gofumpt -l -w .`, `go vet ./...`, `go fix -diff ./...`, `go tool staticcheck ./...`, `go tool govulncheck ./...`, and `go test ./...` (gofumpt, staticcheck, and govulncheck are declared as build-time tools in `go.mod`'s `tool` block). Code is formatted with gofumpt, a stricter superset of gofmt, so use it in place of `go fmt` — CI fails on any file it would change.

Integration tests run via `./scripts/test-integration.sh [-v] [-run Pattern] [any go test flags]`, which loads environment variables from `.env`, builds the binary, sets `TIGER_INTEGRATION=1`, and defaults to `-run Integration`. Every integration test is named `Test*Integration` and starts with `requireIntegration(t)` (duplicated in each package's `main_test.go`), which skips it unless `TIGER_INTEGRATION` is set, or with `requireIntegrationCreds(t)`, which also skips it unless the credentials are set and returns them. Credentials come from `TIGER_PUBLIC_KEY_INTEGRATION`, `TIGER_SECRET_KEY_INTEGRATION`, and `TIGER_API_URL_INTEGRATION`; some tests need none, like the upgrade test against the live release CDN and `TestDocsProxyIntegration` against the production docs MCP server. Optionally, `TIGER_EXISTING_SERVICE_ID_INTEGRATION` tests the database commands against an existing service. CI always sets `TIGER_INTEGRATION`, so pull requests from forks, which don't get the credentials, still run the integration tests that need none.

## Dependency Updates

To upgrade dependencies, run `go get -u -t ./... tool` followed by `go mod tidy`. The `-t` flag and the `tool` target ensure test and tool dependencies are upgraded too, not just those imported by the main build. Then run `go generate ./...` to regenerate the API client and mocks with the new tool versions (CI fails on a stale regeneration), run the pre-commit checks from [Build & Test](#build--test), and commit the regenerated files with the `go.mod`/`go.sum` changes. If a transitive dependency breaks the build or generation, pin it back with `go get <module>@<version>` rather than skipping the upgrade.

### Renovate

Renovate (the hosted Mend app, configured in `renovate.json`) opens dependency update PRs every Monday morning, Eastern time, for releases at least three days old. Non-major updates are grouped into one PR each for Go modules, the build-time tools in `go.mod`'s `tool` block, the Go version (`go.mod`'s `go` directive together with the Dockerfile's `GO_VERSION`), and GitHub Actions. Major updates get their own PRs. The tools group lists its modules by name, so adding or removing a tool in `go.mod` means updating that list in `renovate.json` too — otherwise the tool's updates silently join the Go modules group. Security fixes, from GitHub's Dependabot alerts and OSV, skip the schedule and the release age and always get their own PRs. The Dependency Dashboard issue lists pending updates and can trigger one early.

Renovate runs `go mod tidy` but can't run `go generate`, so a PR that changes generated output (typically the tools group, or a cobra update that changes `docs/cli/`) fails CI. Check out its branch, run `go generate ./...` and the pre-commit checks, fix what they report, and push to the branch. Renovate stops rebasing a branch once someone else has pushed to it.

## Code Generation

The API client and mocks in `internal/api/` are generated from `openapi.yaml`, which is itself a verbatim copy of the Tiger Cloud API's own spec — the single source of truth. Nothing in this chain is edited by hand in this repo: not `client.go`, `types.go`, or `mocks/mock_client.go`, and not `openapi.yaml` either. If the CLI needs something the spec lacks, or the API returns something the spec doesn't describe, the change lands in the upstream spec first; then sync `openapi.yaml` from it and run `go generate ./...` to regenerate everything (CI enforces this — see [CI](#ci)). If the mock is stale, `go vet` will report that it no longer implements the client interface.

Generation is configured by `internal/api/types.yaml` and `internal/api/client.yaml` rather than command-line flags. Both set `name-normalizer: ToCamelCaseWithInitialisms` (generated names capitalize initialisms the Go way: `ServiceID`, not `ServiceId`), with `additional-initialisms` for ones the generator doesn't know (`MemoryGB`, not `MemoryGb`), and `always-prefix-enum-values: true` (enum constants are prefixed with their type: `api.DeployStatusREADY`, so values from different enums can't collide). Keep the two configs in sync with each other — changing either option renames identifiers across the whole codebase.

Generated files are marked `-diff linguist-generated=true` in `.gitattributes`: `-diff` keeps them out of local diffs (`git diff --text` shows the content when needed) and `linguist-generated` folds them in PR review on GitHub, which ignores `-diff`. Give any new generated artifact the same treatment.

## CLI Reference Docs

`docs/cli/` is a generated Markdown reference with one file per command, produced by `cmd/generate-docs`, which walks the command tree with cobra's `doc` package. It runs under `go generate ./...`, so any change to a command, flag, or help text needs a regeneration (CI fails on a stale or missing file). The tool forces `TIGER_EXPERIMENTAL` off for the run, so gated commands never reach the docs.

## Command Architecture

The CLI has **zero global command state**: `buildRootCmd(ctx)` builds the entire command tree fresh on each invocation, and no command uses `init()` registration or package-level flag variables.

- `buildRootCmd` creates the per-invocation `*common.App` and passes it to a `build*Cmd(app)` builder function for each command; group builders add their own subcommand builders in turn. Any command body can reach the config and API client through the App without loading them itself.
- `wrapCommands` wraps the `RunE` of every command in the tree with the shared per-invocation lifecycle: `app.SetFlags(cmd.Flags())` followed by `app.Load(ctx)` (the single config + API client load), disabling color on the output writers when `cfg.Color` is off, starting a background version check (whose output is deferred until after the command's own), and deferred analytics tracking. There are no `PersistentPreRunE`/`PersistentPostRunE` hooks.
- Always use `RunE`, never `Run` — a `Run` command would silently skip the lifecycle. Cobra's built-in `help`, `completion`, and `__complete` commands are added after `wrapCommands` runs (`help` and `completion` by `buildRootCmd`, so their flags get the same help formatting as the rest) and are deliberately left unwrapped, so they never touch the config file, the system keyring, or the network. Completion functions that do need the config or client wrap themselves with `withAppLoad` (`completion_helper.go`).
- Declare flags as local variables inside the builder function. Flags that override config values are the exception — see [Configuration](#configuration).

### One File Per Command

Every command gets its own file in `internal/cmd/`, named to match the command in snake_case: `tiger service create` → `service_create.go`. Group commands with no `RunE` of their own still get a file (`tiger service` → `service.go`). Within a file, package-level constants and variables that other code may reference come first, then the `build*Cmd()` function, then helpers used only by that command. Constants and variables used by just one helper sit directly above it (`colorizeLogEntry`'s styles in `logs_helper.go`). Tests mirror this layout (`service_create.go` → `service_create_test.go`), with package-wide test scaffolding in `main_test.go` and `integration_test.go` as a single cross-command suite.

### Client Installation

The MCP and skills installers share the client registry in `client_helper.go`.
A client entry also supplies help, completion, the client picker, and `pkg/mcpinstall` support.

### Where Helpers Go

Place a helper by who calls it, working down this list until one matches:

1. **One command** → that command's file, even when the helper is large. `db_psql.go` holds the entire `db psql` flow (read-replica selection, password recovery, the psql handoff) and `auth_login.go` the entire OAuth flow — a long file whose contents all serve one command is easier to follow than several short files with scattered entry points.
2. **Several commands in one group** → the group file (`service.go`, `db.go`).
3. **Across groups** → a package-level `<topic>_helper.go` file. The `_helper.go` suffix is reserved for this, so every other file in `internal/cmd` is named after a command.
4. **A genuine standalone utility** — small and isolated, with no notion of a command → `internal/util`. Anything shaped around the CLI stays in `cmd` even if its signature looks generic.
5. **Used by both CLI and MCP** → `internal/common`.

Exception: all shell completion functions — both `ValidArgsFunction` completions and flag-value completions — live in `completion_helper.go`, however many commands use them. Register a flag's completion with `registerFlagCompletion`, mark a flag required with `markFlagRequired`, and hide one with `markFlagHidden` — all three live in `flag_helper.go` and panic on the programming errors cobra reports by returning an error. A flag that takes a path is the one case that needs a completion just to opt back in to filenames: register `dirCompletion`, or `fileCompletion` with the extensions to filter by (or none, for any file).

## Configuration

Configuration is layered, with precedence **flags > `TIGER_*` env vars > config file (`~/.config/tiger/config.yaml`) > defaults**. The complete list of options lives in `internal/config/config.go`, and the global flags in `internal/cmd/root.go` (the two don't correspond one-to-one).

- **There is no global config.** `config.Load` builds a fresh viper instance per call; nothing reads the global viper instance. Commands and MCP handlers read configuration through the App — `app.GetAll()`, `app.GetConfig()`, or `app.GetClient()` — and never call `config.Load` themselves. The only places that load directly are `config.LoadForOutput` (for `tiger config list`) and tests.
- **Pass what you read down the call chain.** Hand the `*config.Config` (plus client and project ID where needed) to the functions that need them rather than reloading. Don't pass the App into `internal/common` helpers — they take the specific values they use, which keeps them usable from both CLI and MCP.
- **The App owns flag precedence.** `config.Load` binds the flags listed in `flagBindings` (`internal/config/config.go`) against the flag set it's given, so a flag bound for one command never leaks into another, and a command that doesn't define a flag simply skips it.
- **Flags that override config values** must be added to `flagBindings` and declared *without* a bound variable (`cmd.Flags().String(...)`, or `Var(new(outputFlag), ...)` for validating flag types), so the only way to read the value is through the config. A variable in scope is an invitation to read the raw flag instead, silently bypassing the env var and config file. Flags that aren't config values stay plain local variables; one that only needs an env-var fallback can read the env var directly (see `--new-password` in `service_update_password.go`).
- **Internal config keys are private.** Keys in `privateDefaultValues` (`internal/config/config.go`) — the endpoint URLs — are settable like any other but hidden from `tiger config list`, wherever their value comes from, unless the hidden `--all` flag is given, and never offered by shell completion. Public keys go in `publicDefaultValues`.
- **Config-derived state lives on the `Config` too.** Credential storage is a set of methods on it (`cfg.StoreCredentials`, `cfg.GetStoredCredentials`, `cfg.RemoveCredentials`), keyed off `cfg.ConfigDir`, and `cfg.Set`/`Unset`/`Reset` write the config file and then reload the struct **in place** — which is how a command's own config change (e.g. `tiger config set analytics false`) becomes visible to the rest of its invocation. `Set` also returns the value as stored, which isn't always its argument (`read_only` normalizes its legacy spellings) — echo the return value to the user, not the input.
- **The active project lives in the stored credentials, not the config file.** Switching projects (`tiger project use`) therefore requires an OAuth login — an API key is scoped to one project — and any project change clears a stale default `service_id` (see `clearStaleDefaultService` in `project_helper.go`, which `auth login` calls too).
- **MCP reloads per request.** The analytics middleware in `internal/mcp/server.go` calls `s.app.Load(ctx)` on every request, so config changes and logins/logouts take effect on the next tool call without restarting the server. Tool handlers read that state and must not load it again.

### Experimental Feature Gating

`TIGER_EXPERIMENTAL` gates commands and MCP tools that aren't ready to be public yet, for whatever reason — including, but not limited to, anything backed by a gateway endpoint marked `x-tigerdata-preview: true` in `openapi.yaml` (those request/response shapes are still in flux, so a surface built on one must always be gated).

It's an env var **only**: deliberately not a config key, not a flag, and hidden from `tiger config list`. `buildRootCmd` reads it once into `app.Experimental`, and the CLI guards its `AddCommand` calls with it while the MCP server guards its `addTool` calls, so when the env var is off the gated commands and tools don't exist at all — no help entry, no completion, not advertised to MCP clients (restart the MCP server after toggling). **Never mention `TIGER_EXPERIMENTAL` in user-facing docs, command help, or error messages.** When a feature graduates, delete the gates on both sides.

A preview field on an otherwise public command or tool (the service `platform` and `iops`) is gated at a finer grain. The CLI registers its flag, help text, and completions only behind `app.Experimental` and drops the field from output (`prepareServiceForOutput`). On the MCP side, the affected input and output types take `Schema(experimental bool)` and leave the property out when it's off, so the schema rejects the parameter, and handlers read `s.app.Experimental` before sending or returning the field.

## Command Patterns

All cobra commands must:

1. Set `SilenceUsage: true` as a literal field on the `cobra.Command` struct of every leaf command (one with a `RunE`), so a bad flag or argument prints only the one-line error rather than a wall of usage text — and because it's on the struct literal, it's already set when cobra reports flag-parsing errors before `RunE` runs. Parent/group commands don't set it: their "unknown command" errors usefully show the available subcommands. `SilenceErrors` is separate and rarely needed — set it only on a command that already reports its own errors (`mcp start http` logs failures through slog).
2. Set `ValidArgsFunction` or `ValidArgs` when the command's arguments have completions to offer — `ValidArgsFunction` for dynamic ones (e.g. service IDs), `ValidArgs` for static lists. A command whose arguments have neither sets nothing: `buildRootCmd` sets the tree's default shell completion directive to `NoFileComp`, so anything without a registered completion — every argument and every flag — offers nothing rather than falling back to filenames.
3. Register a completion for every flag whose values come from a known set, with `registerFlagCompletion` alongside the flag's definition — `outputCompletion()` for `--output` is the one nearly every command with structured output needs. A flag that takes a path registers one too, to opt back in to the filenames the default directive suppresses.
4. Use `RunE`, not `Run` (see [Command Architecture](#command-architecture)).
5. Print through the command — `cmd.Print*` for stdout, `cmd.PrintErr*` for stderr — and read via `cmd.InOrStdin()`. Never use `fmt.Print*` (it bypasses the command's writers, so tests can't capture it) or `os.Stdin`/`os.Stdout`/`os.Stderr` directly — the sole exception is `buildRootCmd` wiring stdout and stderr onto the root command (see [Streams](#streams)). Reach for `cmd.OutOrStdout()`/`cmd.ErrOrStderr()` only where an `io.Writer` is genuinely required (serializers, `tablewriter`, `tea.WithOutput`, helpers in other packages).
6. Pass `cmd.Context()` down into any long-running or cancellable operation, so commands exit promptly on Ctrl+C or SIGTERM.

Further conventions:

- Commands, aliases, and flags are matched **case-insensitively** (configured in `root.go`). Always declare them in lowercase — that's the canonical form — and never create two names differing only in case. Consider adding common aliases (`ls` for `list`, `rm` for `delete`) to match user expectations from other CLI tools.
- Flags use kebab-case, prefer clarity over brevity, and avoid abbreviations (`--no-wait`, not `--nowait`).
- **Boolean flags** follow the GitHub CLI pattern: the positive behavior is the default (no flag needed), and an explicit `--no-<feature>` flag disables it. Don't create mutually exclusive `--enable-X`/`--disable-X` pairs.
- **Destructive operations** (delete, password rotation) require an explicit service ID with no default fallback, prompt the user to type the resource ID to confirm, and offer a `--confirm` flag to skip the prompt for automation. The prompt must be TTY-gated (see [Reading Stdin](#reading-stdin)), and the help text should include a "Note for AI agents: always confirm with the user before performing this destructive operation" warning.
- **Long-running operations** wait for completion by default, with `--no-wait` to return immediately and `--wait-timeout` (a duration) to bound the wait; a timeout exits with code 2 (`common.ExitTimeout`). Use `common.WaitForService`, which shows a spinner on a TTY and plain progress lines otherwise, writing progress to stderr. Resizes are the exception: the API can report a service as `READY` before a resize has started, so `service resize`, `branch resize`, and their MCP tools return once the request is accepted and say the resize is in progress rather than that it has finished.
- **Help text** should document the default behavior and explain how to override it, with examples of common usage in the command's `Example` field rather than in `Long`.

### Service Refs

A command that identifies a service takes a **ref** — its ID, a read replica set ID, or its name — and resolves it through the API, which also returns the whole resource. Never try to tell an ID from a name in the CLI. `tiger service` commands resolve through the `ref` filter on the API's service list (`resolveService`). `tiger branch` and `tiger db` commands use the API's resolve endpoint, whose `type` parameter decides what a ref can name: only branches for `tiger branch` (`common.ResolveBranch`, called by `resolveBranch`), and anything they can connect to — a service, a read replica set, or a branch — for `tiger db` (`common.ResolveConnectionTarget`, called by `resolveConnectionTarget` in `db.go`). The service and branch ref helpers sit side by side in `ref_helper.go`.

- A command that changes the service it resolves uses `resolveServiceForWrite`, which carries the read-only gate; everything else uses `resolveService`.
- Help text shows `[name-or-id]` and says the service "can be given by ID or name". Shell completion offers names, falling back to IDs when what is typed matches an ID instead.
- A name is accepted only as an argument. A configured default must be an ID, and one that resolves by name is refused. The `--service-id` flag completion only offers IDs.
- Destructive commands accept a name, but their confirmation prompt takes only the ID.
- MCP tools stay IDs-only — an intentional divergence, documented at `setServiceIDSchemaProperties`. A tool that goes through the resolve endpoint (the branch tools, `db_query`, `db_schema`, `db_extensions_list`) refuses a match by name.

## Output

### Streams

`buildRootCmd` wraps `os.Stdout` and `os.Stderr` in `util.TermWriter`s and sets them with `cmd.SetOut` and `cmd.SetErr`. Both are **required**: cobra's `cmd.Print*` helpers write to `OutOrStderr()`, which falls back to stderr when no out writer is set, so without them every `cmd.Printf` in the CLI would silently land on the wrong stream. A `TermWriter` routes writes through a colorprofile writer (which downsamples or strips ANSI sequences to suit the terminal) while still exposing the underlying file, so `util.IsTerminal` and BubbleTea see a real terminal. When handing a stream to a child process (`exec.Cmd`), unwrap it with `util.TryUnwrapFile` so the child inherits the file descriptor and its TTY rather than a pipe (`db psql` is the model).

- **stdout** gets the command's primary output: the data payload (table, JSON, YAML, env vars), and in the plain-text path the result text itself.
- **stderr** gets everything else: errors and warnings; interactive UI (confirmation prompts, password prompts, spinners); and progress/status messages that accompany structured output, so a piped stdout stays clean. `tiger service create` is the model — every status line is `cmd.PrintErrf`, and only the final service payload goes to stdout.

Helper functions inside `internal/cmd` take the `*cobra.Command` and print through it. A helper whose whole job is rendering into a writer (the `output*Table` functions) takes an `io.Writer` instead, since `tablewriter` needs one anyway — as its first parameter, matching `util.SerializeToJSON` and `util.SerializeToYAML`. Code in other packages (`internal/common`, `internal/version`) must not import cobra — it takes an `io.Writer` (e.g. `common.WaitForServiceArgs.Output`) and the caller in `internal/cmd` passes `cmd.ErrOrStderr()` or `cmd.OutOrStdout()`.

### Formatting

- Commands with structured output take `-o`/`--output` with `json`, `yaml`, and `table` (the default); some commands support extras (`env`, `bare`). Register the flag with the validating flag types in `flag_helper.go` (`new(outputFlag)` and friends, with no bound variable) and read the value from `cfg.Output` — `output` is a config value.
- Serialize with `util.SerializeToJSON` and `util.SerializeToYAML`. **Don't add `yaml:` struct tags to output types** — `SerializeToYAML` encodes to JSON first and converts, so only `json:` tags matter and the two formats stay consistent (including for generated types that only carry `json:` tags).
- **Structured output is unconditional.** When a command succeeds with a structured format (`json`, `yaml`, `env`), stdout carries a payload in that format and nothing else, whatever the result, so it can always be piped into `jq` and the like. An empty list is `[]`, never a message and never empty output. A message for an empty or fallback result ("No services found.") belongs only in the output function's table case, printed to stderr before the table function would run. `tiger service list` is the model.
- Colored output uses lipgloss styles, restricted to the eight base ANSI colors (`lipgloss.Blue`, `lipgloss.Green`, …) rather than their bright variants or 256-color and true-color values, and without bold; de-emphasize text with `Faint` rather than a grey. That way output follows the user's terminal theme (some themes render bright colors and bold as greys). Render styles unconditionally: the output writers strip colors when the stream isn't a terminal, and the lifecycle disables color on them when `cfg.Color` is off, so commands need no per-command wiring. The `tiger skills install` picker is the model.

### Tone

Status output is plain, concise, and factual: say what happened and stop. No emojis, decorative symbols, or exclamation points, and no "successfully" — the absence of an error already says the operation worked ("Service started.", not "✅ Service has been successfully started!"). Skip filler and encouragement ("your new service", "Ready to get started?"), and drop any line that doesn't tell the user something they can act on. Parallel commands use parallel wording, so create and fork both end with "Service is ready." and every wait line uses the same "(timeout: ...)" form. `tiger service create` is the model. The same applies to the messages MCP tools return.

Warnings and errors follow the same standard. A non-fatal failure prints to stderr as `Warning: <lowercase description>` (`Warning: failed to open browser: ...`), never as a bare "Failed to ..." line or a lowercase `warning:`. Errors state the fix without pleading (`run 'tiger auth login'`, not `please run ...`); when an error has two sentences, the second starts with a capital letter as normal prose (`psql not found. Install the PostgreSQL client tools`).

### Reading Stdin

Read user input through the helpers in `internal/util/read.go` — `util.ReadLine` (one trimmed line), `util.ReadPassword` (no echo, saves and restores terminal state), and `util.ReadAll` (everything, for piped input) — never by driving `bufio`/`term` directly. All three select on `ctx.Done()`, so Ctrl-C unblocks a waiting prompt instead of hanging.

**Every read that prompts the user in real time must be gated on `util.IsTerminal(cmd.InOrStdin()) && util.IsTerminal(cmd.ErrOrStderr())`** — both streams, so the user can both see the question and answer it — and must return an error naming that command's non-interactive alternative when either check fails (e.g. "use --confirm to skip the prompt", or "use --new-password, --auto-generate, or TIGER_NEW_PASSWORD"). Put the gate just before the prompt, in the command body or a helper used only by that command — never in a helper shared across commands — so the error can name the right flag or env var. A prompt that merely *offers* something skips silently instead of erroring, since nothing is being refused — `offerProdProtection` in `auth_login.go` is the one example. The gate is about *prompts*, not reading stdin as such — a read whose whole point is piped input (`util.ReadAll` on a here-doc or a `|`) must not be gated.

`util.IsTerminal` and `util.ReadPassword` are `var`s so tests can replace them (the `withIsTerminal` and `withReadPassword` options in `main_test.go`). `ReadPassword` needs stdin to be a real `*os.File`, so password prompts can't be driven with `cmd.SetIn`; `ReadLine`/`ReadAll` take any `io.Reader` and work fine with it.

### Interactive Terminal UIs

Interactive menus and spinners use BubbleTea v2 (`charm.land/bubbletea/v2`). Always pass all four of these options to `tea.NewProgram`:

- `tea.WithInput(cmd.InOrStdin())` — **always**, even for write-only UIs like spinners. BubbleTea enables the Kitty keyboard protocol, so Ctrl+C arrives as a key press on stdin rather than as a SIGINT; with no input plumbed, the key press is simply lost and Ctrl+C does nothing.
- `tea.WithOutput(cmd.ErrOrStderr())` — interactive UI is not the command's result (see [Streams](#streams)).
- `tea.WithContext(cmd.Context())` — so a SIGTERM caught by `main.go` unwinds the program. Skip it only when the model already has its own cancellation path that would race it, as `common.NewSpinner` does under `WaitForService`.
- `tea.WithoutSignalHandler()` — Ctrl+C is handled as a key press and other signals reach `main.go`'s handler, so BubbleTea's own handler would just be a second owner of the same shutdown.

**Every model must handle `"ctrl+c"` itself** — nothing else will. Write-only programs translate the key press into a `context.CancelFunc` call so background goroutines unwind cleanly; `spinnerModel` in `internal/common/spinner.go` is the model for that. Gate every program on both streams being terminals, just like any prompt (`common.NewSpinner` falls back to printing one message per line otherwise). Because these helpers need both streams, they take the `*cobra.Command`; code in `internal/common` can't import cobra, so `WaitForServiceArgs` and `SpinnerArgs` carry `Input`/`Output` fields the caller fills in.

## Error Handling

- Error strings start with a **lowercase** letter, so they read correctly when a caller wraps them (`fmt.Errorf("failed to get service: %w", err)`). A leading proper noun or initialism keeps its capitalization (`API key validation failed`); if that reads awkwardly, reword so the identifier isn't first (`missing required option: ClientName`). Log messages are the opposite — they start with a capital letter.
- Use `errors.New` for static error strings; use `fmt.Errorf` only when you need format verbs.
- Handle every error — never ignore one or assign it to `_` (at minimum, print a warning).
- Cleanup that can fail (closing a reader, removing a temporary directory) is called explicitly on the success path, with its error returned, and also deferred as best-effort cleanup for the error paths, where a more important error is already being returned. This relies on the cleanup being safe to call twice, so use it only for idempotent operations. `writeSkill` in `skills_install.go` is the model.
- Return errors from `RunE`; never call `os.Exit` in a command. For specific exit codes, wrap with `common.ExitWithCode`, and map API errors to exit codes with `common.ExitWithErrorFromStatusCode`. The exit codes are defined in `internal/common/errors.go`, and `main.go` honors a `common.ExitCodeError` anywhere in the error chain.
- After checking an API response's status code, nil-check the parsed body (`resp.JSON200`, etc.) before using it — a nil body indicates a bug and should return `errors.New("empty response from API")`.
- Operations that connect to a database should check `ConnectionTarget.CheckReady` first and translate `common.ErrPaused`/`common.ErrNotReady` into actionable messages.
- Open every pgx connection from `ConnectionDetails.ConnConfig`, which bounds the attempt to each address separately (`common.ConnectTimeout`), and give a psql child the same bound with the `PGCONNECT_TIMEOUT` entry from `common.ConnectTimeoutEnv` (`buildPsqlCommand` is the model). Both defer to a non-empty `PGCONNECT_TIMEOUT` the user sets. A host can resolve to several addresses, and the per-address bound lets a connection fall through to one that answers. A command's own timeout (`db ping --timeout`, `db query --timeout`) is a context deadline over the whole operation, so its default should leave room for that fallback.

## HTTP Requests

All outgoing HTTP requests use the shared `api.HTTPClient` defined in `internal/api/client_util.go`, which has a built-in 30-second request timeout and sets the CLI's User-Agent on every request. `NewTigerClient` and `NewTigerClientWithToken` use it automatically; for requests outside the API client, use `api.HTTPClient` directly rather than `http.DefaultClient` or a new `http.Client`. If a request needs a shorter timeout, set one via `context.WithTimeout`; if it needs a longer one, clone `api.HTTPClient` and override its `Timeout` so the User-Agent is preserved (see `upgradeHTTPClient` in `internal/cmd/upgrade.go`).

## Logging

Only the MCP server logs. `newLogger(w)` (`internal/cmd/logger_helper.go`) points the standard `log` package at `w` and returns `slog.Default()`; `tiger mcp start` calls it with `cmd.ErrOrStderr()` and hands the logger to `mcp.NewServer` and through it to the MCP SDK, so the SDK's session-lifecycle lines land on the same stream. Callers that only enumerate capabilities (`mcp list`/`get`, completion) pass nil, which becomes a discarding logger.

- There is no level configuration and no `--debug` flag: log at `Info` or above — a `Debug` call silently goes nowhere.
- Attach errors with `slog.Any("error", err)`, not a pre-formatted string. Log messages start with a capital letter (the opposite of error strings).
- Keep statements sparse: log failures that would otherwise be swallowed (the docs-proxy registration errors are the model), and startup lines that report *removed* capabilities (the docs proxy disabled, write tools skipped in read-only mode) so a client can see why a tool it expected is missing. A default `tiger mcp start` is silent — don't add per-step tracing of work that succeeded.
- Everything outside `internal/mcp` writes to stdout/stderr directly rather than logging. Never add log statements to CLI commands — print with `cmd.Print*`/`cmd.PrintErr*`, or return an error.

## MCP Server

The server exposes two kinds of tools: native Tiger tools for service management and database operations (one file per tool), and documentation tools proxied from a remote docs MCP server (see [Docs Proxy](#docs-proxy)).

### Server State

`NewServer(ctx, app, logger, transport)` takes the already-loaded `*common.App` and keeps it on the `Server` along with the logger and the transport it will be started with (see [Local Files](#local-files)). The experimental gate and the docs-proxy settings are read once here at startup (a client must restart the server to pick up changes to those), as are read-only mode's startup decisions — which write tools get registered, and the warning in the server instructions. The analytics middleware, though, reloads the App on every request, so handlers see current config and credentials — including the live `read_only` value in the per-call gates (see [Read-Only Mode](#read-only-mode)). Handlers therefore never load anything themselves — they read `s.app.GetAll()`/`GetClient()`/`GetConfig()` and log via `s.logger`.

### One File Per Tool

Every tool gets its own file in `internal/mcp/`, named to match the tool (`service_create` → `service_create.go`), laid out in this order:

1. The `<Tool>Input`/`<Tool>Output` structs and their `Schema()` methods.
2. `new<Tool>Tool()`, returning the `*mcp.Tool`.
3. The `handle<Tool>` handler method on `*Server`.
4. Helpers used only by that tool.

Registration lives in `server.go` (`registerServiceTools`, `registerDatabaseTools`), so adding a tool means one new file plus one `addTool` line. Shared schema helpers and API-to-output conversion live in `utils.go`.

### Tool Schemas

Generate the base schema from the struct with `util.Must(jsonschema.For[Input](nil))`, then enhance it in the type's `Schema()` method:

- Set a `Description` on every field there, never through `jsonschema` struct tags, so all schema detail for input and output types alike lives in one place.
- Use the JSON Schema properties (`Default`, `Minimum`/`Maximum`, `Enum`, `Pattern`, `MaxLength`, …) both to document values for AI assistants and to reject invalid arguments before they reach the handler.
- Illustrative values never go inline in a description string. A field whose values form a fixed, exhaustive set gets an `Enum` and nothing more; every other field gets `Examples`, and a preferred value is signalled with `Default`. The one exception is a description that says which enum values apply when, which the enum itself can't express (the per-platform `cpu_memory` combinations in `setCPUMemorySchemaProperties`).
- Every tool's descriptions must stand alone. Clients that search tools may load one without the others, so don't rely on another tool's description to explain a parameter.
- The MCP SDK applies schema defaults to the raw arguments before unmarshaling them into the input struct, so a handler reads a defaulted field directly and never re-applies the default itself.
- `jsonschema.For` doesn't call the `Schema()` methods of nested types, so a nested output type's `Schema()` (or, for a property that must stay nullable, its `set*SchemaProperties` helper) is wired in explicitly by the enclosing type's `Schema()` — `ServiceListOutput` is the model.
- Accessing a property that doesn't exist in the generated schema panics at startup, which keeps the schema and the struct in sync.
- Fields without `omitempty`/`omitzero` are **required**. An optional field with a struct (non-pointer) type must use `omitzero`, because `omitempty` has no effect on struct values and the field would silently stay required.

### Annotations

Every tool sets `Annotations`: read-only tools set `ReadOnlyHint`, write tools set `DestructiveHint` and `IdempotentHint`, and all of them set `OpenWorldHint` to false — the tools act only on the Tiger Cloud API and the user's own services, a closed domain rather than an open world of arbitrary external entities.

### User Confirmation

A destructive tool that needs a human in the loop asks through MCP elicitation, rather than relying on the client's tool approval or the model's own judgment. Typically that means confirming an action against a service tagged `PROD`, while `DEV` services proceed without a prompt. `service_delete` is the model:

- The handler never calls the SDK's `Elicit` directly. It returns the prompt as an input request on the tool result, and the SDK runs the handler again with the user's answer attached to the request — so everything before the prompt runs twice and must be cheap and repeatable.
- Check the client's capabilities before prompting. A client that can't elicit gets an error telling the agent to ask the user to run the CLI command instead; the action never proceeds silently.
- The shape of the prompt is up to the tool. Most have the user type the service ID back, as the CLI does, using the shared `serviceIDConfirmationRequest` and `serviceIDConfirmed` in `elicitation.go`, but a plain accept/decline or a different field may suit another tool.
- Only an explicit confirmation proceeds. A decline, a dismissal, or a wrong answer returns a non-error result saying the user cancelled, so the model doesn't treat it as a failure to retry.
- The tool description should say that the tool prompts the user itself, so agents don't ask for confirmation first and the user isn't asked twice.

The CLI can be used to get around the MCP server's safeguards: `tiger config set read_only off` disables read-only mode, and `--confirm` skips the confirmation prompts that PROD elicitation stands in for. Text the server sends to agents should therefore never tell an agent to run a CLI command itself. Where the CLI is the way forward, it should tell the agent to ask the user to run the command.

### Local Files

A tool parameter that reads a file on the server's machine (`db_query`'s `file`) depends on the transport. Only a stdio server is known to share a machine with its client, so under any other transport the tool leaves the parameter out of its schema, which then rejects it. `mcp list`, `mcp get`, and completion describe the stdio server, since that's what a default `tiger mcp start` runs.

Over stdio, reads are confined to the server's working directory — the directory the client launched it in — by going through `os.Root`, which also refuses symlinks that lead out of it. Unlike the CLI's path flags, such a path never has environment variables expanded: it comes from the model, and expansion would let it read the server's environment back out. `readWorkingDirFile` in `db_query.go` is the model.

### Docs Proxy

`proxy.go` connects to the docs MCP server (pg-aiguide, at `docs_mcp_url`) as the server starts, and re-offers whatever the docs server advertises (tools, prompts, resources and resource templates, and completions), forwarding each request to it. If the docs server can't be reached, the server starts without the docs features and logs why. The connection comes before the server is created, because whether the server handles completions is fixed then.

The proxy calls the docs server as a client in its own right (`ProxyClient`): it negotiates its own protocol version, never forwards the agent's `_meta`, which describes the agent's own connection, and advertises no capabilities, so it never promises the docs server a feature it can't relay. Likewise, it doesn't pass the docs server's `_meta` back to the agent, which would show the agent the docs server's identity. Input requests the docs server returns anyway are passed back to the agent rather than answered by the proxy, and the agent's retry is forwarded with its answers.

The proxy isn't a tool, so its tests (`proxy_test.go`) have their own harness rather than `runToolTests`: each `proxyTest` case starts a fake docs server with the given `docsFeatures`, makes one request of Tiger MCP as an agent (`callTool`, `getPrompt`, `readResource`, `complete`, or `listOffered`), and asserts the response the agent gets, compared as JSON, and the methods the docs server received. The runner also asserts that every client the docs server saw was the proxy as a client in its own right, that it received the agent's params unchanged apart from `_meta`, and that Tiger MCP closes cleanly. `TestDocsProxyIntegration` runs on the same harness against the production docs server (see [Build & Test](#build--test)).

## Read-Only Mode

`cfg.ReadOnly` is a `config.ReadOnlyMode` — `all`, `prod`, or `off` (`prod` protects only services tagged `PROD`). `config.Load` normalizes every value through `parseReadOnlyMode`, which also accepts the legacy boolean spellings, so nothing downstream sees an unnormalized value. Every write/destructive surface on both planes gates through one of the two checks in `internal/common/read_only.go` — on the CLI side that's the `RunE` of `service create`, `fork`, `start`, `stop`, `rename`, `resize`, `update-password`, `delete`, `backup region add`, `backup region remove`, `db create role`, and every `branch` command that writes (`create` — also reachable as `service branch` — `delete`, `start`, `stop`, `resize`, `rename`, `update-password`); on the MCP side, the handlers of the write tools listed in `readOnlyGatedTools`:

- `common.CheckReadOnly(cfg, tag)` — for a caller that has the target's environment tag: read off a service it already holds via `common.ServiceEnvironmentTag(service)` (what `resolveServiceForWrite` does on the CLI side), or the tag about to be requested (`--environment` on `service create`/`fork`, and the `environment` parameter of the matching MCP tools, both defaulting to `DEV`).
- `common.CheckReadOnlyByServiceID(ctx, cfg, client, projectID, serviceID)` — the same verdict from an ID, fetching the service to read its tag. The fetch happens only under `prod` (`all` refuses and `off` allows without one), and a failed fetch is a refusal. Only the MCP write tools that don't already hold the service need it.

Gotchas when adding a gated surface: a replica set is judged on its *own* tag, never its primary's; a branch has no tag and is always judged as DEV (`common.BranchEnvironmentTag`), never by its parent's, so `prod` leaves branches of a PROD service writable; `prod` refuses *creating* a `PROD` service too (otherwise it would create services it then can't stop or delete), so `create`/`fork` gate on the tag they're about to request; the MCP server skips registering write tools only under `all` — under `prod` they stay registered and refuse per call, with a `prod` variant of the server instructions explaining that; and where the verdict is wanted as a boolean, write `CheckReadOnly(…) != nil` rather than a wrapper, so grepping `CheckReadOnly` finds every gate. `CheckReadOnly` requires a tag so it can't silently ignore `prod`; the one shortcut allowed is refusing the blanket case before a fetch the command was making anyway (`if cfg.ReadOnly.BlocksAll() { return common.ErrReadOnly }`), then still gating once the service arrives — on the CLI side `resolveServiceForWrite` does both, so a command gets that order by calling it.

## CLI/MCP Synchronization

- Where a CLI command and an MCP tool cover the same operation they come in pairs (`tiger service create` ↔ `service_create`). When changing one, apply the same change to the other so they stay aligned.
- **Not everything is paired, and that's fine.** Plenty of CLI commands have no MCP tool and vice versa — e.g. `tiger project use` deliberately has no tool, because a per-request MCP session must not switch a process-wide default shared with other sessions. Don't treat an unpaired surface as a gap to be filled: adding a counterpart is a design decision, not a sync fix.
- Some paired surfaces differ on purpose too (different defaults, different output shapes). Before syncing away a difference, ask whether it's intentional, and document intentional differences in code comments.
- Code that both sides need belongs in a shared package — `internal/common` for business logic with config/api dependencies, `internal/util` for small dependency-light utilities — never in `internal/cmd` or `internal/mcp`.

## Analytics

Usage tracking is automatic via middleware, so new commands and tools normally need no tracking code:

- CLI commands are tracked by `wrapCommands` with event names like `"Run tiger service create"`, capturing elapsed time, user-provided flags, and success/failure.
- MCP tool calls are tracked by `analyticsMiddleware` in `internal/mcp/server.go` with event names like `"Call service_create tool"`, along with resource reads and prompt requests. Every MCP event also carries details of the client from the session's `initialize` handshake — name, version, protocol version, and advertised capabilities (`clientInfo` in `server.go`).

**Sensitive data must never reach analytics.** The `ignore` list in `internal/analytics/analytics.go` filters flag and tool-parameter names (write flag names with underscores: `public-key` → `public_key`). When adding a command or tool that handles passwords, keys, SQL queries, connection strings, or similar, add the field names there. Positional arguments are tracked through `analytics.Args`, which redacts the sensitive ones per command path — add a case there when adding a command whose positional argument may carry sensitive text (`tiger feedback` is the model), and prefer a flag over a positional argument where the choice is open.

## Go Style

- Pre-allocate slices when the length is known: `make([]T, len(source))` with index assignment, rather than appending into an empty slice.
- Use `new(expr)` for pointer-to-value expressions — `new("mydb")`, `new(5.0)`, `new(api.DeployStatusREADY)` — instead of declaring a single-use variable to take its address (Go 1.27).
- Use multi-line struct literals when initializing more than one field, one field per line with a trailing comma; a literal setting zero or one field can stay on a single line.

## Testing

Never accept a state where tests are failing.

### CLI Commands

Command tests live in `internal/cmd`, one test file per command file, all table-driven on the shared harness in `main_test.go`:

- `runCommand(t, args, setupMock, opts...)` builds the real root command via `buildRootCmd`, injects the generated mock API client (`mocks.MockClientWithResponsesInterface`) through `app.SetClientFactory`, runs against an isolated `t.TempDir()` config directory (always passing `--analytics=false --version-check=false`), and returns captured, ANSI-stripped stdout/stderr plus the `Execute` error. The result also carries `cfg` — the config that invocation actually resolved — so precedence can be asserted on what the command saw; it's nil when nothing loaded, which is what `checkNotLoaded` asserts for help and completion.
- Test cases use the `cmdTest` struct and run through `runCmdTests` — **one inline table per test function** (`runCmdTests(t, []cmdTest{...})`), with all shared setup above the literal; never split cases into multiple lists or append to the slice. The `wantErr`/`wantStdout`/`wantStderr` fields normally hold plain strings asserted with **exact** matching (a go-cmp diff) — that's the standard. Left unset, the output fields assert the stream is empty; when `wantErr` is set and `wantStderr` isn't, stderr is expected to be `"Error: <wantErr>\n"`. Only when output is inherently nondeterministic (random OAuth state, OS-dependent error text, huge generated schemas) may a field hold a matcher instead — `matchRegexp`, `matchPrefix`, or `matchFunc` — with a comment saying why exact matching is impossible. A case proving something *didn't* happen (a gate letting a request through, say) is still a full case with exact expected output, not a looser "wasn't refused" check. Extra assertions go in the optional `checks` slice (`checkExitCode`, `checkDefaultService`, `readConfigFile`, `readStoredCredentials`, …); helpers that build a check return `checkFunc`.
- Options configure the run: `withStdin`, `withEnv`, `withConfig` (seed config-file keys), `withStoredCredentials`, `withClientError`/`withNotLoggedIn`, `withIsTerminal`, `withReadPassword`, `withOpenBrowser`, `withContext`. Options that stub or seed process-global state are built on `withSetup` (t-scoped hooks) — a new stub of global state gets its own `with*` option there, not a standalone helper or inline stubbing in one test. Before writing a new mock/check helper, look for an existing shared one in `main_test.go` or the group's test file (`sampleService`, `expectGetService`, `httpResponse`, …).
- A case that waits on a timer — anything reaching `common.WaitForService`'s poll loop via `--wait` — sets `synctest: true` to run inside a `testing/synctest` bubble. Time there is virtual, so write the realistic durations (a one-second poll interval, a thirty-second timeout) rather than shrinking them to keep the test fast. The bubble's clock also always starts at the same instant, so a case whose request depends on `time.Now()` (`tiger service logs` sends it as the default upper bound) sets `synctest` too and spells that time out as a plain literal. Don't combine `synctest` with a loopback `httptest.NewServer`: real network I/O never durably blocks, so the bubble hangs until the test binary's own timeout.
- Mock expectations use `validCtx` for context arguments and **exact request structs** — don't use `gomock.Any()` as a shortcut when the expected value is known; it's acceptable only for truly nondeterministic values (e.g. a generated password), with a comment explaining why. `httpResponse(status)` and `sampleService(overrides...)` keep tables concise.
- Tests never touch the system keyring: `runCommand` starts every run with a fresh in-memory keyring (`keyring.MockInit()`), and every package's `TestMain` calls `testutil.Main`, which installs one too as a backstop. `testutil.Main` also scrubs inherited `TIGER_*` env vars (preserving `TIGER_*_INTEGRATION`) and `PG*` env vars, which pgx and psql read, so tests never read the developer's environment, and pins `time.Local` to UTC so local-time output can be asserted with plain literals — never mutate `time.Local` mid-run. A package that gains its first test gets the same one-line `TestMain`.
- Seed a config file with `withConfig`, or `writeConfigFile(t, dir, values)` outside `runCommand` — it writes only the given keys, so everything else resolves from defaults. Tests elsewhere that just need a `*config.Config` build one as a struct literal.
- Order test cases by the command's execution flow, so the table reads like a walkthrough of the function. Every case in which the command fails comes first, in the order the code reaches it: typically flag parsing, auth, argument/flag validation, the read-only gate, network/API errors, the nil response body, then any failure found later (a requested password that isn't available, a wait timeout). The cases in which it succeeds follow, grouped by output format — table, then json, then yaml, then any extras such as env — each group opening with its plain case. Within a group, the rest also follow the execution flow, and a variation tested in several groups (a missing field, say) takes the same position in each. `tiger branch get` is the model.
- Slice tests by command, never by feature. A behavior that spans commands (the read-only gate, say) is tested as cases in each affected command's table, not as one cross-command test looping over commands — each command's table must stay the single place where its full behavior is read and extended.
- Test commands as a whole through `runCommand`; don't unit-test individual helpers unless their behavior is genuinely unreachable through a command (a Bubble Tea model that needs a real TTY, SQL builders that only execute over a live connection). Such a test keeps a comment saying why it's helper-level, and the command tests stub the helper through a seam — a package-level `var` replaced by a `withSetup`-based option (`withSelectProject` in `auth_login_test.go` is the model). Commands that reach a real database (pgx) or spawn external binaries test their error paths only — the success paths are covered by `integration_test.go`.
- A stub works like a mock expectation: it takes the arguments it expects up front and diffs the whole struct against them when called, rather than checking fields one by one or recording what it received for a later check to inspect — `withExecuteQuery` in `db_query_test.go` is the model.

### MCP Tools

MCP tool tests live in `internal/mcp`, one test file per tool file, table-driven on the shared harness in `main_test.go`, which mirrors the command harness in shape, naming, and layout:

- `runTool(t, tool, args, setupMock, opts...)` builds a real server with `NewServer` over the generated mock API client and an isolated `t.TempDir()` config directory (analytics off, docs proxy disabled), connects an in-memory MCP client, and calls the tool through the SDK's actual request path, so schema validation, middleware, and elicitation round trips are all exercised. It returns the `CallToolResult`, the transport error if the call itself broke, and the prompt the tool raised, if any.
- Test cases use the `toolTest` struct and run through `runToolTests` — one inline table per test function, as with `cmdTest`, and with the same field names: `mock` registers mock expectations, `opts` configures the run, `checks` holds extra assertions. `wantErr` holds the exact text of the error result and `wantOutput` the exact structured content; left unset, they assert success and no structured content respectively. A case that calls a gated tool without the experimental gate never reaches a handler, so instead of a result it asserts the SDK's transport error with `wantCallErr` (exact text). Cases are ordered as in the command tests, without the format groups: failures in the order the code reaches them (schema validation comes before the handler), then successes in execution-flow order.
- Options configure the run, the counterparts of the command tests' `with*` options: `withConfig` seeds the config file the server starts with, which also decides which tools are registered; `withConfigAfterStart` rewrites it once the server is running, for behavior driven by a config change the per-request reload picks up; `withClientError`/`withNotLoggedIn` make the client factory fail; `withExperimental` turns on the experimental gate so the gated tools are registered; `withTransport` builds the server for HTTP instead of stdio; `withClientCapabilities` overrides what the MCP client advertises; and `withKeyringError` makes password storage fail. As in the command tests, a stub of package-level state is a `with*` option built on `withSetup`, written under the stub rule above (`withFetchServiceSchema` in `db_schema_test.go` is the model), never a bare hook in one case.
- A case that expects the tool to prompt sets `wantPrompt` (the `ElicitParams` as the client receives them) and answers it with `withElicitation` (the user's `ElicitResult`). That option is also what gives the client elicitation support, so a case without it proves the tool copes with a client that can't prompt.
- `synctest: true` works as in the command tests, both for a case that reaches `common.WaitForService`'s poll loop via a tool's `wait` parameter and for one whose request depends on `time.Now()`.
- Mock expectations follow the same rules as the command tests (`validCtx`, exact request structs, `httpResponse`, `sampleService`, `sampleReplica`, `expectGetService`); a tool that prompts runs its handler twice per call, so it expects its lookups with an explicit `Times`. As with `runCommand`, every case starts with a fresh in-memory keyring. The mock controller reports through `mockReporter`, so an unexpected call inside a handler, which runs on a server goroutine, fails the call at once with gomock's message rather than hanging it.

## Documentation

After changing commands, MCP tools, config options, or flags, check and update **README.md** (user-facing documentation), **CLAUDE.md** (this file), and **docs/development.md** (development guide) to keep them in sync with the implementation, and run `go generate ./...` to regenerate the CLI reference in `docs/cli/`.

### Public Repository

This is a public repository that anyone can read. Nothing in it — code, comments, tests, documentation, commit messages, or PR descriptions — should link to or reference private or internal resources: internal repos, Slack channels or threads, internal documents, ticket trackers, or any other information that isn't already public. Describe the motivation for a change in the change itself rather than pointing at an internal discussion of it.

### Maintaining This File

This file is pulled into every agent session, so unnecessary detail bloats context and distracts more than it helps. When a change introduces or alters a pattern, update this file — but hold additions to its style:

- **Concise and high-level.** Describe the intent and the pattern; let the code be the source of truth for the details. No code snippets or good/bad examples — name the file or identifier that models the pattern ("`tiger service create` is the model") and let the reader look there.
- **State the current convention plainly**, without justifying it against historical or rejected alternatives — future readers don't need to know about patterns that no longer exist.
- **Organized top-down.** Overview, architecture, and repository structure first; specific patterns and practices below. Put new guidance in the section where a reader would look for it — extend an existing section rather than appending a new one at the bottom, and give a topic its own section only when it outgrows its home.
- **Complete sentences.** Concise means selective about what to include, not clipped fragments — a rule the reader has to re-read saves nothing.
- **No enumerations that will drift.** Prefer pointing at a greppable identifier (`readOnlyGatedTools`) over listing its contents; keep an explicit list only where no such identifier exists and the inventory is doing real work (the CLI read-only gates).

## CI

`test.yml` runs the test suite on pull requests and pushes to `main`. CI needs no keyring setup — `TestMain` swaps in the in-memory mock. It also runs `go generate ./...` and fails on any resulting diff, so hand edits to generated files, a stale regeneration after a spec change, or a new command without its reference page don't merge.

## Releases

Creating a release automatically triggers a build and publish via GoReleaser. To create a new release, follow these steps:

1. Make sure you are on `main` and up to date (`git pull`).
2. Find the latest tag to determine the current version: `git tag --sort=-v:refname | head -5`
3. Ask the user whether this is a **major**, **minor**, or **patch** bump — do not assume — and compute the next version.
4. Create the release, which creates the tag and triggers the workflow:
   ```bash
   gh release create v<NEXT_VERSION> --generate-notes --latest
   ```
5. If the user asks to watch the workflow, wait for the `Release` run to appear (it starts once the tag's `Release tag` run finishes), then:
   ```bash
   gh run watch $(gh run list -w Release -L 1 --json databaseId -q '.[0].databaseId')
   ```

The release's tag starts `release-tag.yml`, which in turn starts `release.yml` through its `workflow_run` trigger. `release.yml` runs in the `release` GitHub environment, which holds the publish secrets. It checks out the tag, which must be on `main` and be the newest `v*` tag there, and runs GoReleaser (configured in `.goreleaser.yaml`) to build and publish everywhere at once: GitHub Releases binaries for macOS/Linux/Windows, the Homebrew formula in `timescale/homebrew-tap`, binaries in the `tiger-cli-releases` S3 bucket behind `https://cli.tigerdata.com` (used by the install script and Homebrew), Debian/RPM packages on PackageCloud, the Docker image on `ghcr.io/timescale/tiger-cli`, and the `server.json` manifest (rendered from `server-template.json`) to the MCP registry. Always release this way — never push a tag directly, so every release has a GitHub release behind it. Release tags can't be moved or deleted once created.

Only `release.yml` may use the `release` environment.

# OmniView

<p align="center">
  <img src="resources/omniview.png" alt="OmniView Logo" width="1000">
</p>

<p align="center">
  <img src="https://img.shields.io/badge/License-Proprietary-red" alt="License">
  <a href="https://github.com/BasuruK/OmniInspect/actions/workflows/go.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/BasuruK/OmniInspect/go.yml" alt="Build">
  </a>
  <a href="https://github.com/BasuruK/OmniInspect">
    <img src="https://img.shields.io/github/languages/top/BasuruK/OmniInspect" alt="Top Language">
  </a>
  <a href="https://github.com/BasuruK/OmniInspect">
    <img src="https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat&logo=go" alt="Go">
  </a>
  <a href="https://github.com/BasuruK/OmniInspect">
    <img src="https://img.shields.io/badge/PL/SQL-FF0000?style=flat&logo=oracle" alt="PL/SQL">
  </a>
  <a href="https://github.com/BasuruK/OmniInspect">
    <img src="https://img.shields.io/badge/C-A8B9CC?style=flat&logo=c" alt="C">
  </a>
    <a href="https://github.com/BasuruK/OmniInspect">
    <img src="https://img.shields.io/github/stars/BasuruK/OmniInspect" alt="Stars">
  </a>
</p>

<!-- TABLE OF CONTENTS -->
<details>
  <summary>Table of Contents</summary>
  <ol>
    <li>
      <a href="#project-description">Project Description</a>
      <ul>
        <li><a href="#key-functionality">Key Functionality</a></li>
      </ul>
    </li>
    <li><a href="#install">Install</a></li>
    <li>
      <a href="#project-structure">Project Structure</a>
    </li>
    <li>
      <a href="#prerequisites">Prerequisites</a>
      <ul>
        <li><a href="#required-software">Required Software</a></li>
        <li><a href="#platform-specific-requirements">Platform-Specific Requirements</a></li>
      </ul>
    </li>
    <li>
      <a href="#building-from-source">Building from Source</a>
      <ul>
        <li><a href="#quick-start-recommended">Quick Start (Recommended)</a></li>
        <li><a href="#manual-build-steps">Manual Build Steps</a></li>
        <li><a href="#makefile-targets">Makefile Targets</a></li>
      </ul>
    </li>
    <li>
      <a href="#ui-structure">UI Structure</a>
      <ul>
        <li><a href="#screen-flow">Screen Flow</a></li>
      </ul>
    </li>
    <li>
      <a href="#architecture">Architecture</a>
    </li>
    <li>
      <a href="#message-flow">Message Flow</a>
    </li>
    <li><a href="#mcp-server-model-context-protocol">MCP Server</a></li>
    <li><a href="#roadmap">Roadmap</a></li>
    <li><a href="#contributing">Contributing</a></li>
    <li><a href="#license">License</a></li>
    <li><a href="#citations">Citations</a></li>
  </ol>
</details>

## Project Description

OmniView (also known as OmniInspect) is a Message Passing TUI (Text User Interface) application that enables sending event messages and debug traces from Oracle Database. It provides real-time tracing capabilities through Oracle Advanced Queuing (AQ) with a blocking consumer pattern for reliable message delivery.

The application consists of two main components:

1. **Go Desktop Application** - A TUI application that connects to Oracle Database and listens for trace messages
2. **PL/SQL Package (OMNI_TRACER_API)** - Oracle database objects that handle message enqueueing and dequeuing

## Install

Download the latest release from the [Releases](https://github.com/BasuruK/OmniInspect/releases) page.

### macOS (Apple Silicon)

1. Download `OmniTracer-macos-arm64-<version>.dmg`.
2. Open it and drag **OmniTracer** onto **Applications**. If you have no admin rights, drag it to `~/Applications` instead (Finder: Go > Home > Applications).
3. Eject the disk image, then open OmniTracer from Applications. macOS blocks it the first time because the app is not signed with an Apple Developer ID. Allow it once:
   System Settings > Privacy & Security > scroll down > **Open Anyway** > Open, then enter your login password. (The button is available for about an hour after the blocked attempt.)
4. OmniTracer opens in Terminal.

Do not run it straight from the disk image or from Downloads. macOS then runs it from a temporary read-only copy and it cannot update itself; it tells you to move it to Applications.

**Updates.** On start, OmniTracer checks for a new release and offers to install it (`Y`). It replaces the binary inside the app (`OmniTracer.app/Contents/MacOS/omniview`) and restarts in the same Terminal window. Release notes of an installed update are saved to `~/Library/Application Support/OmniTracer/RELEASE_NOTES.md`. Updates come from the `omniview-darwin-arm64-<version>.tar.gz` release asset (checked against its `.sha256`); you only need the `.dmg` for the first install. That tarball holds the bare `omniview` binary, for anyone who prefers it without the app.

**Running from a shell.** The program inside the app is a normal command-line binary. Put it on your PATH with one line (no admin rights; the folder must be on your PATH):

```sh
mkdir -p ~/.local/bin && ln -sf /Applications/OmniTracer.app/Contents/MacOS/omniview ~/.local/bin/omniview
```

(use `~/Applications/OmniTracer.app/...` if you installed there). Updates still land in the app, because the updater follows the link to the real file. `omniview --version` prints the version.

**Remove.** Drag OmniTracer from Applications to the Bin, and delete `~/Library/Application Support/OmniTracer` and, if you made it, `~/.local/bin/omniview`. OmniTracer keeps its settings and log (`omniview.bolt`, `omniview.key`, `omniview.log`) in the folder it is started from, which is your home folder when opened from the app; delete those too if you want a clean slate.

**Coming from an older macOS release?** Earlier macOS releases do not start, and their update packages were never applicable, so they cannot update themselves. Do one manual download of the `.dmg` and install it as above.

### Windows

1. Download `omniview-windows-amd64-*.zip`.
2. Extract it and run `.\omniview.exe` from PowerShell. The binary is not installed on PATH. Windows updates itself in place as before.

To build from source instead, see [Building from Source](#building-from-source).

## Key Functionality

OmniView supports multiple methods for sending trace messages to Oracle Database:

1. **Global Trace Procedure** - For general-purpose tracing visible to all subscribers
2. **Subscriber-Specific Procedures** - For targeted messages to specific subscribers
3. **Webhook Integration** - For forwarding messages to external systems

### Global Trace Message

The primary general-purpose function for tracing:

```sql
OMNI_TRACER_API.Trace_Message(
    message_    IN CLOB,
    log_level_  IN VARCHAR2 DEFAULT 'INFO'
);
```

This procedure sends a trace message to an Oracle AQ sharded queue. The OmniView application listens for these messages and displays them in real-time.

**Parameters:**
- `message_` - The trace message content (CLOB)
- `log_level_` - Log level (e.g., 'INFO', 'WARN', 'ERROR', 'DEBUG')

**Example Usage:**
```sql
-- Send a simple trace message
BEGIN
    OMNI_TRACER_API.Trace_Message('Processing started', 'INFO');
END;

-- Send a JSON payload
BEGIN
    OMNI_TRACER_API.Trace_Message(
        '{"order_id": 12345, "status": "completed"}',
        'INFO'
    );
END;
```

### Webhook Integration

OmniInspect supports forwarding trace messages to external HTTP endpoints via webhooks. This enables integration with external monitoring systems, log aggregators, or custom alerting pipelines.

```sql
OMNI_TRACER_API.Trace_Message_To_Webhook(
    message_    IN CLOB,
    log_level_  IN VARCHAR2 DEFAULT 'INFO'
);
```

This procedure sends a trace message with a flag that signals the OmniView application to forward it to the configured webhook URL. The webhook URL must be configured in the OmniView application (prompted on first run).

**Parameters:**
- `message_` - The trace message content (CLOB)
- `log_level_` - Log level (e.g., 'INFO', 'WARN', 'ERROR', 'DEBUG')

**Prerequisites:**
- A webhook URL must be configured in OmniView (the application prompts for this on first run)
- The receiving endpoint must accept POST requests with JSON payload

**Example Usage:**
```sql
-- Send a trace message to webhook
BEGIN
    OMNI_TRACER_API.Trace_Message_To_Webhook('Alert: High latency detected', 'WARN');
END;

-- Send JSON data to webhook
BEGIN
    OMNI_TRACER_API.Trace_Message_To_Webhook(
        '{"alert": "cpu_high", "value": 95, "threshold": 90}',
        'ERROR'
    );
END;
```

> **Important Security Notice**: The `Trace_Message_To_Webhook` function includes basic SSRF (Server-Side Request Forgery) protection that blocks localhost, private IP ranges (RFC1918), link-local addresses, and common cloud metadata endpoints. However, this protection is limited and may not cover all potential security risks. Users are advised to ensure that webhook requests are sent only to secure, trusted endpoints. The maintainers of this open-source project accept no responsibility for any damages or security issues that may arise from the use of this feature. Please exercise caution and validate all webhook URLs before use in production environments.
>
>| Category | Blocked |
>|----------|---------|
>| Localhost | `localhost`, `0.0.0.0`, `::` |
>| Private IPs | `10.x.x.x`, `172.16-31.x.x`, `192.168.x.x` |
>| Link-local | `169.254.x.x` |
>| Cloud metadata | `169.254.169.254`, `metadata.google.internal` |
>| IPv6 equivalents | `::1`, `fe80::/10`, `fc00::/7` |
>
> **Note**: VPN ranges, proxy chains, DNS rebinding attacks, and other advanced SSRF vectors are **not** covered.

### Named Subscriber Procedures

OmniInspect supports multi-subscriber tracing with automatically generated, subscriber-specific procedures. When a subscriber is registered in OmniView, the system generates a custom procedure whose name is built from the subscriber's `FunnyName()` alias and that routes messages specifically to that subscriber.

**Procedure Signature:**
```sql
OMNI_TRACER_API.TRACE_MESSAGE_<FUNNY_NAME>(
    message_       IN CLOB,
    log_level_     IN VARCHAR2 DEFAULT 'INFO',
    process_name_  IN VARCHAR2 DEFAULT NULL
);
```

**Parameters:**
- `message_` - The trace message content (CLOB)
- `log_level_` - Log level (e.g., 'INFO', 'WARN', 'ERROR', 'DEBUG')
- `process_name_` - Optional process identifier.

**Example Usage:**

For a subscriber whose `FunnyName()` is `WEBAPP`, OmniView generates the procedure `TRACE_MESSAGE_WEBAPP()`:

```sql
-- Send a message to the WEBAPP subscriber
BEGIN
    OMNI_TRACER_API.TRACE_MESSAGE_WEBAPP('User login initiated', 'INFO');
END;

-- Send with process name for better organization
BEGIN
    OMNI_TRACER_API.TRACE_MESSAGE_WEBAPP(
        'Processing payment order #12345',
        'INFO',
        'payment_service'
    );
END;

-- Send an error message
BEGIN
    OMNI_TRACER_API.TRACE_MESSAGE_WEBAPP(
        'Database connection timeout',
        'ERROR'
    );
END;
```

> **Note**: The procedure name is based on the subscriber's auto-generated funny name, not the subscriber's display name. OmniView assigns each subscriber a unique funny name (e.g., `WEBAPP`, `BARNACLE`) at registration time, and the generated procedure always uses that funny name. If you change a subscriber's display name in OmniView, the existing procedure name (and the PL/SQL code calling it) remains unchanged.

**Benefits:**
- **Subscriber-Specific**: Messages are routed directly to the target subscriber
- **Auto-Generated**: Procedures are created automatically when you register a subscriber in OmniView
- **Persistent**: Procedures persist across application restarts
- **Process Tracking**: Optional process name parameter helps organize and filter related messages

## Project Structure

OmniView follows a hexagonal layout with a small composition root, core domain and ports, service layer, and adapters for Oracle, BoltDB, config, and the Bubble Tea UI. Supporting PL/SQL, CGO, scripts, assets, and reference docs live alongside the Go code, while the detailed source tree is documented in [docs/source-tree-analysis.md](docs/source-tree-analysis.md).

Key areas:

- `cmd/omniview/` - application entry point and wiring
- `internal/core/` - domain models and port interfaces
- `internal/service/` - business logic orchestration
- `internal/adapter/` - Oracle, storage, config, and UI implementations
- `assets/` and `scripts/` - embedded SQL, setup, and maintenance helpers
- `docs/` - architecture and deeper project references

## Prerequisites

Before building OmniView, ensure you have the following installed:

### Required Software

| Requirement | Version | Description |
|-------------|---------|-------------|
| **Go** | see `go.mod` | Programming language |
| **make** | Any recent version | Build automation |

OmniView talks to Oracle through one of two drivers, chosen at build time (see
`internal/adapter/storage/oracle/doc.go`):

| Platform | Driver | Extra requirements |
|----------|--------|--------------------|
| macOS, Linux | [go-ora](https://github.com/sijms/go-ora) (pure Go, `CGO_ENABLED=0`) | **None.** No Oracle Instant Client, no C compiler. One self-contained binary. |
| Windows | ODPI-C (cgo) | Oracle Instant Client 23.7+, a GCC toolchain (MinGW), Python (for the ODPI setup script) |

Oracle Database 19c and newer are the supported targets (tested on 19c).

### Platform-Specific Requirements

#### macOS (Apple Silicon) and Linux
- Nothing beyond Go and make. `make build` produces a single binary.

#### Windows
- Oracle Instant Client for x64, extracted to `C:\oracle_inst\instantclient_23_7`
- Download from: [Oracle Instant Client Windows x64](https://www.oracle.com/database/technologies/instant-client/winx64-64-downloads.html)
- Follow the ODPI-C steps below.

## Building from Source

### Quick Start on macOS / Linux

```bash
git clone https://github.com/BasuruK/OmniInspect.git
cd OmniInspect
make build        # pure Go, no cgo; produces ./omniview
./omniview
```

### Quick Start on Windows (ODPI-C)

The easiest way to set up and build the project is using the provided setup script:

```bash
# Clone the repository
git clone https://github.com/BasuruK/OmniInspect.git
cd OmniInspect

# Run the setup script with automatic build
python scripts/setup_odpi.py --make

# Run the application
./omniview
```

### Manual Build Steps (Windows)

macOS and Linux need no manual steps (`make build`). On Windows:

#### 1. Install Oracle Instant Client

Download and extract Oracle Instant Client to `C:\oracle_inst\instantclient_23_7`:
[Windows x64 Instant Client download](https://www.oracle.com/database/technologies/instant-client/winx64-64-downloads.html)

#### 2. Set Up ODPI-C Library

The ODPI-C library provides Go bindings for Oracle Database. Run the setup script:

```bash
# Without building (just setup)
python scripts/setup_odpi.py

# Or with automatic build
python scripts/setup_odpi.py --make
```

This script will:
- Download ODPI-C v5.6.4 from GitHub
- Extract header files to `third_party/odpi/include/`
- Copy source files to `third_party/odpi/src/`
- Build the ODPI-C shared library

#### 3. Build the Application

Use the Makefile to build:

```bash
# Build the application
make build

# Or with a specific version
make build VERSION=v1.0.0

# Build and run
make run
```

#### 4. Run the Application

```bash
./omniview
```

On first run, the application will:
1. Prompt you to enter your Oracle database connection details (host, port, database name, username, password)
2. Create a local BoltDB database file (`omniview.bolt`) to store your settings
3. Deploy the OMNI_TRACER_API package to your Oracle schema
4. Initialize the tracer queue
5. Register a subscriber
6. Start listening for trace messages

#### Switching to a Different Database

OmniView supports multiple database configurations with dynamic switching via the TUI. To switch databases:

1. Press `Ctrl+D` to open the Database Settings overlay
2. Select a different database from the list or add a new one
3. The application will dynamically switch to the selected database

## Makefile Targets

| Target | Description |
|--------|-------------|
| `make build` | Build the Go application |
| `make build VERSION=x.x.x` | Build with specific version |
| `make run` | Build and run the application |
| `make odpi` | Build only ODPI-C library (Windows only) |
| `make deps` | Check/build dependencies |
| `make clean` | Remove all build artifacts |
| `make test` | Run tests |
| `make install` | Install Go dependencies |
| `make release VERSION=x.x.x` | Build and package for distribution |
| `make publish VERSION=x.x.x` | Build, tag and push release (GitHub Actions handles packaging) |
| `make help` | Show available targets |

> **Important**: Always use `make run` or `make build` instead of `go run cmd/omniview/main.go`. On Windows the Makefile sets the CGO environment variables (library paths) that the ODPI-C driver needs to compile and link; on macOS/Linux it builds with `CGO_ENABLED=0` for the pure-Go driver.

## Architecture

OmniView uses a Hexagonal (Ports and Adapters) architecture:

```text
┌─────────────────────────────────────────────────────────────────┐
│                      Application Bootstrap                      │
│                    (cmd/omniview/main.go)                       │
└─────────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────────┐
│                        Services Layer                           │
│  ┌──────────────┐  ┌──────────────┐  ┌──────────────┐           │
│  │   Tracer     │  │  Permission  │  │  Subscriber  │           │
│  │   Service    │  │   Service    │  │   Service    │           │
│  └──────────────┘  └──────────────┘  └──────────────┘           │
└─────────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────────┐
│                      Adapters Layer                             │
│  ┌──────────────┐  ┌──────────────┐  ┌──────────────┐           │
│  │   Oracle     │  │   BoltDB     │  │    Config    │           │
│  │   Adapter    │  │   Adapter    │  │   Loader     │           │
│  └──────────────┘  └──────────────┘  └──────────────┘           │
└─────────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────────┐
│                    External Systems                             │
│  ┌──────────────┐  ┌──────────────┐                             │
│  │    Oracle    │  │    Local     │                             │
│  │  Database    │  │    Storage   │                             │
│  └──────────────┘  └──────────────┘                             │
└─────────────────────────────────────────────────────────────────┘
```

## Message Flow

```text
┌─────────────────┐     Trace_Message()      ┌─────────────────┐
│  Oracle PL/SQL  │ ────────────────────────▶│  OMNI_TRACER    │
│     Code        │                          │     QUEUE       │
└─────────────────┘                          └────────┬────────┘
                                                      │
                                                      │ Dequeue
                                                      ▼
┌─────────────────┐     Display            ┌─────────────────┐
│  OmniView TUI   │ ◀──────────────────────│   Blocking      │
│   (Console)     │                        │   Consumer      │
└─────────────────┘                        └─────────────────┘
```

## UI Structure

OmniView uses a screen-based TUI architecture built with Bubble Tea v2 and Lipgloss. The application flows through the following screens:

### Screen Flow

```
┌─────────────┐     Animation Complete    ┌─────────────┐
│  Welcome    │ ─────────────────────────▶│  Loading    │
│  (Animated  │                           │  (Progress  │
│   Logo)     │                           │   Steps)    │
└─────────────┘                           └───────┬─────┘
                                                  │
                               Config Not Found   │
                              ┌───────────────────┘
                              │
                              ▼
                     ┌─────────────┐     ┌─────────────┐
                     │ Onboarding  │     │    Main     │
                     │ (Database   │     │  (Trace     │
                     │  Config)    │     │   Console)  │
                     └─────────────┘     └──────┬──────┘
                                                │
                                                ▼
                                         ┌─────────────┐
                                         │  Database   │
                                         │  Settings   │
                                         │  (Overlay)  │
                                         └──────┬──────┘
                                                │
                                                ▼
                                        ┌─────────────┐
                                        │   Add       │
                                        │  Database   │
                                        │   Form      │
                                        │  (Modal)    │
                                        └─────────────┘
```

## MCP Server (Model Context Protocol)

OmniView ships an in-process MCP server for Cursor, Claude, and other MCP-compatible clients. It is **not** a separate binary and is **not** started from this repository. The TUI process owns it. If OmniView is not running, the MCP endpoint is down.

### Agent setup (do this, in order)

When a user points you at this repository and asks to install or configure the MCP:

1. Confirm OmniView is installed. Prefer a [release binary](#install). Do not `go run` this repo to stand up MCP.
2. Start OmniView and wait until the TUI is up. The MCP listener starts with the app, not before.
3. Connect over streamable HTTP at `http://127.0.0.1:54332/mcp`. Do not use stdio. Do not spawn a second MCP process.
4. Write the client config below. No bearer token or Authorization header is required. Enable the `omniview` server in the IDE or coding platform.
5. Verify with `get_status`. Confirm MCP startup succeeded, port 54332 is available, and the client loaded this configuration.

Available tools: `get_status`, `list_databases`, `add_database`, `connect_database`, `set_broadcast_mode`, `list_traces`, `clear_traces`, `get_trace_method`.

### Client config

Prefer user-level configuration.

**Cursor:** user `~/.cursor/mcp.json` (preferred), or project `.cursor/mcp.json`  
**Claude Code:** the client's user-level or secret storage (preferred), or project `.mcp.json`  
**Other MCP hosts:** same `mcpServers` shape.

The MCP listener is local-only (`127.0.0.1`), has no bearer authentication, and retains Origin and Host validation. Other local processes can access its tools. Existing token files and BoltDB token entries are no longer read or written; old Authorization headers are ignored.

```json
{
  "mcpServers": {
    "omniview": {
      "url": "http://127.0.0.1:54332/mcp"
    }
  }
}
```

> **Claude Code** also requires `"type": "http"`. A `url` without `type` is treated as stdio and fails to load:

## Roadmap
  
### Completed

- [x] Trace Message View in Client
- [x] Single database sign in
- [x] Domain Driven Design refactor
- [x] Trace Message webhook integration
- [x] New UI with BubbleteaV2/Lipgloss
- [x] Multiple database support with dynamic switching
- [x] Multi-subscriber support with subscriber-specific procedure generation
- [x] Dynamic subscription management and targeted message delivery
- [x] MCP server: shared trace buffer, connector, and 7 tools (status, broadcast, databases, traces)

### Planned

- [ ] Save Trace Messages to file integration
- [ ] Connection health/latency/queue/message per second checking
- [ ] Light theme support

<p align="right">(<a href="#">back to top</a>)</p>

## Contributing

Contributions are welcome. Please feel free to submit a Pull Request.

## License

Copyright (c) 2026 Basuru Balasuriya. All Rights Reserved.

This software is the exclusive property of Basuru Balasuriya ("the Author"). See the [LICENSE](LICENSE) file for full terms and conditions.

## Star History

<p align="center">
  <a href="https://star-history.com/#BasuruK/OmniInspect">
    <img src="https://api.star-history.com/svg?repos=BasuruK/OmniInspect&type=Date" alt="Star History">
  </a>
</p>

## Citations

If you use OmniView in your research or project, please cite it using the following format:

### BibTeX

```bibtex
@software{Balasuriya2026OmniView,
  author  = {Basuru Balasuriya},
  title   = {OmniView: Oracle Database Message Passing TUI Application},
  year    = {2026},
  url     = {https://github.com/BasuruK/OmniInspect},
  license = {Proprietary}
}
```

### APA Style

Balasuriya, B. (2026). *OmniView: Oracle Database Message Passing TUI Application* (Version 0.1.1) [Software]. Retrieved from https://github.com/BasuruK/OmniInspect

### Chicago Style

Balasuriya, Basuru. 2026. *OmniView: Oracle Database Message Passing TUI Application* (Version 0.1.1). Software. https://github.com/BasuruK/OmniInspect.

---

<p align="center">
  Built with 💖, by Basuru Balasuriya
</p>



<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <img src="assets/logo-light.svg" alt="Centrext logo" width="120">
</picture>

# Centrext

**One shared, governed memory for all your AI tools.**

Explain something once to Claude Code. Cursor and Claude Desktop already know it.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Status](https://img.shields.io/badge/status-alpha-orange)
![Storage](https://img.shields.io/badge/storage-local%20%C2%B7%20encrypted-2ea44f)
![Protocol](https://img.shields.io/badge/protocol-MCP-6E56CF)

[Quick start](#-quick-start) · [Connect](#-connect-your-ai-tools) · [How it works](#-how-it-works) · [Trust](#-trust-and-review) · [Search](#-search) · [CLI](#-cli) · [Security](#-security)

</div>

---

## ✨ Why

Every AI tool keeps its own memory, so you repeat yourself, decisions get lost, and agents work from different assumptions.

Centrext is one local store that every connected agent reads from and writes to, with rules about who may change what. A `CLAUDE.md` file is shared too, so here is what Centrext adds:

| | Markdown file in the repo | Centrext |
|---|---|---|
| **Clients** | Each tool reads its own file | Claude Code, Cursor and Claude Desktop share one store |
| **Plain chats** | No repo, no file | Your Personal namespace follows you |
| **Trust** | Every line looks equally true | Verified, session-confirmed and agent-noticed are kept apart |
| **History** | Git history of one file | Immutable revisions, with the agent that wrote each one |
| **Access** | Anyone with the file | One revocable token per client, scoped to namespaces |

## 🚀 Quick start

Requires Go 1.26 or newer. No C toolchain is needed, because SQLite is pure Go and encrypted.

```bash
git clone https://github.com/RHL-RWT-01/Centrext.git && cd Centrext && go install ./cmd/centrext
```

Create your encrypted store:

```bash
centrext init
```

Then [connect your AI tools](#-connect-your-ai-tools), and check the setup:

```bash
centrext doctor
```

Start a new session and say *"remember that orders live in PostgreSQL"*. Open another tool and ask which database to use.

## 🔌 Connect your AI tools

Every tool talks to Centrext over [MCP](https://modelcontextprotocol.io) as its own agent, with its own revocable token. Tokens stay in your OS keychain, and configs only ever name the client.

| Tool | Command | What it sets up |
|---|---|---|
| **Claude Code** | `centrext connect claude-code` | MCP server for all projects, plus a session-start hook that adds the project summary |
| **Cursor** | `centrext connect cursor` *(inside each project)* | `.cursor/mcp.json` and a rules file Centrext keeps current (it's git-ignored) |
| **Claude Desktop** | `centrext connect claude-desktop` | MCP server in Claude Desktop's config. Chats use your Personal namespace |
| **Any other MCP client** | `centrext connect NAME --manual` | Registers the agent and prints the config to paste |

Restart the tool afterwards. Running `connect` again repairs the setup and reuses the same agent.

### Claude Code

```bash
centrext connect claude-code
```

This needs the `claude` CLI on your PATH; if it's missing, Centrext prints the command to run. Optionally, let Centrext add the most relevant saved item to each prompt. The matching happens on your machine:

```bash
centrext connect claude-code --prompt-context on
```

### Cursor

Cursor is set up per project, so run this inside each one, or pass `--dir`:

```bash
centrext connect cursor
```

### Claude Desktop

```bash
centrext connect claude-desktop
```

Quit Claude Desktop completely (including from the menu bar) and reopen it.

### Other MCP clients

Windsurf, VS Code, Codex, Gemini CLI, Zed and other MCP clients connect by hand. Pick a short name for the tool:

```bash
centrext connect windsurf --manual
```

Centrext prints a config like this. It never contains a token:

```json
{
  "mcpServers": {
    "centrext": {
      "command": "/Users/you/go/bin/centrext",
      "args": ["mcp", "--client", "windsurf"]
    }
  }
}
```

Paste it where your tool reads MCP servers. Use the printed `command` path, and add `"--workspace", "<project folder>"` to `args` if the tool can pass its project folder.

<details>
<summary>Where common tools keep their MCP config</summary>

<br/>

| Tool | File | Format |
|---|---|---|
| Windsurf | `~/.codeium/windsurf/mcp_config.json` | `mcpServers`, as above |
| Gemini CLI | `~/.gemini/settings.json` | `mcpServers`, as above |
| VS Code | `.vscode/mcp.json` | `"servers": { "centrext": { "type": "stdio", "command": …, "args": […] } }` |
| Codex CLI | `~/.codex/config.toml` | `[mcp_servers.centrext]` with `command = "…"` and `args = ["mcp", "--client", "codex"]` |
| Zed | `settings.json` | `"context_servers": { "centrext": { "command": …, "args": […] } }` |

These locations change between versions; if one doesn't work, check the tool's MCP documentation.

</details>

### Disconnect

```bash
centrext disconnect cursor
```

This removes the config Centrext wrote, revokes the agent and deletes its token. Anything the agent proposed stays in `centrext review`.

## 🧭 How it works

```mermaid
flowchart LR
    CC[Claude Code] -- MCP --> C((centrext))
    CU[Cursor] -- MCP --> C
    CD[Claude Desktop] -- MCP --> C
    C --> DB[(Encrypted SQLite<br/>~/.centrext)]
    C -. session summary .-> CC
    C -. rules file .-> CU
    C -. server instructions .-> CD
```

1. **Save.** An agent saves something when you say "remember this", or after asking you once a choice is settled.
2. **Govern.** Centrext rejects secrets, sets the trust level from *how* the item arrived (never from what the agent claims), and stores an immutable revision.
3. **Deliver.** Every session starts with a short summary of the project's decisions and conventions. Agents search for more before they pick a schema, an API or a dependency.

Projects are recognized from the git remote, so SSH and HTTPS clones and worktrees share context. Chats without a folder use your Personal namespace.

## 🛡️ Trust and review

| Trust | How an item gets it |
|---|---|
| `user_verified` | You approved it outside the chat, with `centrext review` |
| `session_confirmed` | You asked an agent to remember it, or agreed when it asked |
| `agent_reported` | An agent noticed it without asking. Never in summaries, and expires after 30 days |

Agents can't raise trust, delete context, or change anything you verified. Those actions wait for you:

```bash
centrext review
```

## 🔎 Search

Agents search with `context_search`, and you can use `centrext context search`. Search is full-text by default, ranked by trust, and never returns superseded, deleted or expired items. Results that score far below the best match are dropped, so a query doesn't return items that share only one common word.

Access is checked first: search only ever looks inside the namespaces the agent may read, and ranking never widens that.

<details>
<summary><b>Semantic search</b>: find paraphrases through a hosted embeddings API (optional)</summary>

<br/>

```bash
centrext embeddings set --provider openai
```

```bash
centrext embeddings key
```

You can also pipe the key in when you set the provider: `centrext embeddings set --provider voyage --key-stdin < keyfile`.

Providers are `openai`, `voyage`, or any `openai-compatible` endpoint (with `--base-url` and `--model`). The base URL must use https; plain http is only allowed for `localhost` and `127.0.0.1`. The key is kept in the OS keychain, never in the config file. `CENTREXT_EMBEDDINGS_KEY`, then the provider's own variable (`OPENAI_API_KEY`, `VOYAGE_API_KEY`), override the keychain.

With embeddings on, search is hybrid: full-text and vector similarity are each scaled to 0 to 1, blended, and weighted by trust. Without them, ranking is exactly the full-text ranking.

Privacy rules:

- **`local_only` namespaces are never sent.** Embedding sends text to the provider, so it only covers namespaces whose policy allows content to leave the device. New namespaces are `local_only`, and stay full-text until you opt one in:

  ```bash
  centrext namespace policy NAMESPACE local_primary
  ```

  A search limited to `local_only` namespaces doesn't send the query either.
- **Queries that contain secrets are never sent.** They are searched full-text only.
- **Failures fall back to full-text.** If the API errors or takes longer than 4 seconds, the search returns full-text results and prints a warning to stderr.

Vectors are stored in the encrypted store, one per item version and model, so a revised item gets a new vector and superseded, deleted or expired items are never matched. They are computed during searches (up to 64 items per search), or all at once with `centrext embeddings sync`. See coverage with `centrext embeddings show` or `centrext doctor`, and turn embeddings off with `centrext embeddings off`.

</details>

<details>
<summary><b>Per-prompt context</b>: give Claude Code the right decision before it asks (opt-in experiment)</summary>

<br/>

```bash
centrext connect claude-code --prompt-context on
```

Each prompt is matched against saved context **on your machine**, and the best clear match is added to what Claude sees. Matching is always full-text, even with embeddings on, so the prompt is never stored or sent anywhere. It's tuned for precision:

- an item must match at least two distinct words of the prompt,
- only user-verified, trusted or session-confirmed items qualify; `agent_reported` observations never do,
- nothing already delivered in the session is repeated,
- at most one item, within about 400 tokens, is added.

Turn it off with `--prompt-context off`.

</details>

## 💻 CLI

| Command | What it does |
|---|---|
| `init` | Create the encrypted store and your Personal namespace |
| `connect` / `disconnect CLIENT` | Set up or remove `claude-code`, `cursor`, `claude-desktop`, or any MCP client with `--manual` |
| `doctor` | Check the store, clients, generated files and repos for leaked tokens |
| `store status / reencrypt` | Show the store's encryption, or upgrade an older store to AES-XTS |
| `review [approve / reject ID]` | Approve or reject what agents proposed |
| `context search / list / show / history / add / verify / delete` | Find and manage saved context |
| `namespace list / create / link / policy` | Manage namespaces, their identities and storage policy |
| `link NAMESPACE` | Pin a repo to a namespace with a `.centrext` file |
| `export` | Write the repo's verified decisions to `.centrext-export/` for teammates |
| `embeddings set / key / show / sync / off` | Optional semantic search |
| `stats` | See what gets saved, and how often other agents retrieve and use it |
| `agent register / list / grant / revoke` | Manage agents and their access |
| `mcp`, `hook` | Started by your clients, not by you |

## 🔐 Security

- **Encrypted at rest.** AES-XTS page encryption, with the key in the OS keychain. On machines without a keychain, such as headless Linux and WSL, keys go to files only you can read.
- **Durable.** Every acknowledged write is flushed to disk, including on macOS.
- **No tokens in config files.** Each client's token is kept in the keychain, and configs only say `--client cursor`. Centrext stores only token hashes.
- **Secrets are rejected.** Writes that contain keys, tokens or passwords are refused.
- **Instructions aren't trusted.** Text an agent read can never become trusted memory by itself.
- **Local by default.** New namespaces are `local_only`. Nothing leaves the device until you change a namespace's policy.
- **Limit:** local agent identity gives attribution and revocation. It isn't a boundary against code running as your OS user.

## 📊 Measured, not guessed

Ranking changes are judged on a labeled set in `internal/eval`: 30 items, 60 search queries and 34 prompts. The set is synthetic, so treat these numbers as a baseline.

| | Result |
|---|---|
| Search, all queries | 83% precision@5, 90% recall@5, 0 stale results |
| Search, paraphrased queries | 49% precision@5, 64% recall@5, which is the gap embeddings target |
| Per-prompt context | 93% precision; silent on all 14 prompts with no answer |

`go test ./internal/eval` runs the full-text, hybrid and per-prompt evaluations offline and fails if any falls below its recorded floor or returns a stale item. The hybrid run uses a deterministic offline embedder, so it checks the wiring and guards against regressions; it says little about quality with a real model. Raise the floors when ranking improves, and never lower them to make a change pass.

## 🗺️ Roadmap

- [x] **0.1 Local runtime:** encrypted store, namespaces, immutable revisions, proposals, agents
- [ ] **0.2 Multi-agent:** MCP server; Claude Code, Cursor and Claude Desktop; `connect`, `doctor` *(built; the real-client hit-rate check is left)*
- [ ] **0.3 Context intelligence:** eval set, hosted embeddings, hybrid ranking, per-prompt context *(in progress)*
- [ ] **0.4 Hybrid sync:** cloud API, shared namespaces, web chat apps
- [ ] **0.5 Enterprise:** org namespaces, RBAC, audit, retention

## 🛠️ Develop

```bash
go test ./...
```

```bash
go test ./internal/eval -v
```

<details>
<summary>Project layout</summary>

```
cmd/centrext              CLI, MCP server and hook entry points
internal/domain           entities, validation, invariants (no I/O)
internal/policy           who may do what; secret detection
internal/application      use cases shared by every transport
internal/retrieval        query building, ranking, token budgets
internal/workspace        project identity from a folder (marker, git)
internal/transport/mcp    MCP tools, resources and prompts
internal/connect          client setup, Cursor rules file, doctor
internal/session          what hooks already delivered in a session
internal/infrastructure   encrypted SQLite, OS keychain, embeddings client
internal/eval             labeled retrieval set and metrics
```

</details>

<details>
<summary>Recording embedding vectors for the eval</summary>

<br/>

Hybrid results are measured with vectors recorded once from a provider and replayed offline. Recording sends only the synthetic eval set:

```bash
CENTREXT_EVAL_RECORD=openai OPENAI_API_KEY=... CENTREXT_EVAL_SWEEP=1 go test ./internal/eval -run Hybrid -v
```

</details>

Data lives in `~/.centrext`. Set `CENTREXT_HOME` to use another folder.

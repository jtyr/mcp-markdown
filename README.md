# mcp-markdown

MCP server sharing rules, skills and slash commands written in Markdown with
coding agents (e.g. [Claude Code](https://claude.com/claude-code) or
[OpenCode](https://opencode.ai)).

The server reads the Markdown files from the rules and the commands
directories and reloads them whenever a directory changes (e.g. when a
Kubernetes ConfigMap is updated). When a coding agent connects, the server
tells it to look up the relevant rules before it works with a file, runs a CLI
tool or starts a task. The commands are offered to the user as slash commands.

Both directories can be ConfigMap volumes: the hidden `..data` and
`..<timestamp>` directories created by Kubernetes are ignored and only the
visible files (symlinks into `..data`) are read.

## Rules

Every `*.md` file in the rules directory (including subdirectories) is a rule.
The name of the rule is the path of the file without the `.md` extension (e.g.
`yaml` or `github/actions`). Hidden files and directories are ignored.

The YAML front matter is optional:

```markdown
---
description: Structure of Terraform code and how to run Terraform
paths:
  - "**/*.tf"
tools:
  - terraform
tags:
  - iac
---

# Terraform

- Always run `terraform plan` before `terraform apply`.
```

| Field         | Description                                                              |
| ------------- | ------------------------------------------------------------------------ |
| `title`       | Title of the rule (defaults to the first `#` heading)                    |
| `description` | One-line description shown in the list of rules (defaults to the title)  |
| `paths`       | Glob patterns (with `**` and `{a,b}`) of the files the rule applies to   |
| `tools`       | CLI tools the rule applies to (defaults to the last element of the name) |
| `tags`        | Additional keywords for the free-text search                             |

The paths are matched against every trailing part of the given file path so
both relative and absolute paths work (e.g. `/home/me/repo/charts/Chart.yaml`
matches `**/Chart.yaml` as well as `Chart.yaml`).

## Commands

Every `*.md` file in the commands directory (including subdirectories) is a
slash command served as an MCP prompt. The name of the command is the path of
the file without the `.md` extension where `/` is replaced by `-` (e.g.
`git/commit.md` becomes `git-commit`).

```markdown
---
description: Review the changes on the current branch
arguments:
  - name: focus
    description: What to focus on (e.g. security or performance)
    required: false
---

Review the changes of the current branch. Focus on {{ focus }} if given.
```

| Field         | Description                                                                                   |
| ------------- | --------------------------------------------------------------------------------------------- |
| `title`       | Title of the command (defaults to the first `#` heading)                                      |
| `description` | Description shown when selecting the command (defaults to the title)                          |
| `arguments`   | Arguments in the order they are passed (`name`, `description`, `required`), or just the names |

The body is sent to the agent as the user message with these placeholders
replaced:

- `{{ name }}` (or `{{name}}`) by the value of the declared argument `name`
  (empty if not given),
- `$ARGUMENTS` by the values of all declared arguments separated by a space.

If the command doesn't declare any argument but uses `$ARGUMENTS`, it gets a
single optional argument called `arguments`. Other text (e.g. `$1` in a shell
snippet or `{{ .Values }}` in a Helm template) is left untouched.

The coding agents prefix the command with the name the server was added
under:

- Claude Code: `/markdown:review (MCP)` in the command list, also invocable as
  `/mcp__markdown__review security`
- OpenCode: `/markdown:review security`

The arguments are passed positionally, separated by spaces.

## MCP features

- **Instructions** sent to the agent on connect, telling it to call
  `find_rules` before working with files, tools or tasks. The text doesn't
  list the rules so it stays the same when the rules change. It can be
  replaced by the `--instructions-file` flag.
- **Tools** (all read-only):
  - `find_rules` returns the full content of the rules matching the given file
    `paths`, `tools` or free-text `query`. If nothing matches, it returns the
    list of all rules.
  - `list_rules` returns the names, descriptions, paths and tools of all
    rules.
  - `get_rule` returns the content of a rule by its name.
- **Resources**: every rule is published as `rule://<name>` (plus the
  `rule://{+name}` template). The clients are notified when the list of rules
  or a subscribed rule changes.
- **Prompts**: every command is published as a prompt. The clients are
  notified when the list of commands changes.

## Configuration

Every flag can be set by an environment variable with the `MCP_MARKDOWN_`
prefix (e.g. `MCP_MARKDOWN_RULES_DIR` for `--rules-dir`). Run
`mcp-markdown --help` for the full list.

| Flag                    | Default                                      | Description                                                     |
| ----------------------- | -------------------------------------------- | --------------------------------------------------------------- |
| `--name`                | `mcp-markdown`                               | Server name reported to the clients                             |
| `--title`               | `Markdown rules`                             | Human-readable server title reported to the clients             |
| `--rules-dir`           | `/rules`                                     | Directory with the rules                                        |
| `--commands-dir`        | `/commands`                                  | Directory with the commands (empty disables them)               |
| `--transport`           | `http`                                       | `http` (Streamable HTTP) or `stdio`                             |
| `--listen`              | `:8080`                                      | Listen address                                                  |
| `--path`                | `/mcp`                                       | Path of the MCP endpoint                                        |
| `--stateless`           | `true`                                       | Stateless mode (no sessions, any replica can serve any request) |
| `--watch`               | `true`                                       | Reload the rules and commands when the directories change       |
| `--instructions-file`   |                                              | File replacing the built-in instructions                        |
| `--max-query-results`   | `3`                                          | Maximum number of rules returned for the free-text query        |
| `--log-level`           | `info`                                       | `debug`, `info`, `warn` or `error`                              |
| `--log-format`          | `json`                                       | `json`, `logfmt` or `text`                                      |
| `--auth`                | `none`                                       | `none`, `token` or `oidc`                                       |
| `--auth-token`          |                                              | Comma-separated list of accepted tokens (`token`)               |
| `--auth-token-file`     |                                              | File with the accepted tokens, one per line (`token`)           |
| `--public-url`          |                                              | Public URL of the MCP endpoint (`oidc`)                         |
| `--oidc-issuer`         |                                              | OIDC issuer URL, e.g. Dex (`oidc`)                              |
| `--oidc-audiences`      |                                              | Accepted audiences, i.e. the client IDs (`oidc`)                |
| `--oidc-scopes`         | `openid,email,profile,groups,offline_access` | Scopes advertised to the clients (`oidc`)                       |
| `--oidc-user-claim`     | `email`                                      | Claim used as the user ID (`oidc`)                              |
| `--oidc-allowed-groups` |                                              | Groups allowed to access the server, empty allows all (`oidc`)  |

A missing commands directory is not an error; the commands are loaded once
it appears. The server is ready once the rules directory is loaded.

To run multiple instances with different sets of files from the same image,
give each instance its own `--name` (e.g. `MCP_MARKDOWN_NAME=team-a`). Note
that the coding agents use the name given when adding the server (e.g.
`claude mcp add ... team-a ...`) for the tool and command prefixes; the server
name is what they show as the server's identity.

The server exposes also `/healthz`, `/readyz` and the Prometheus metrics on
`/metrics` (without authentication).

### Authentication

- `none` - no authentication (e.g. for internal networks).
- `token` - static bearer tokens (`Authorization: Bearer <token>`).
- `oidc` - JWTs issued by an OIDC provider (e.g.
  [Dex](https://github.com/dexidp/dex)). The server validates the signature,
  the issuer, the expiration and the audience, and serves the [OAuth Protected
  Resource Metadata](https://datatracker.ietf.org/doc/html/rfc9728) pointing
  the clients to the provider. Dex doesn't support the dynamic client
  registration, so every client needs a pre-registered (public) client with
  the redirect URI of its callback.

## Local testing

The [Taskfile](https://taskfile.dev) provides the common commands (run `task`
to list them). The rules and commands are taken from `./examples/rules` and
`./examples/commands` unless the `RULES_DIR` and `COMMANDS_DIR` variables are
set (e.g. in the `.env` file):

```shell
task test
task run RULES_DIR=~/path/to/rules COMMANDS_DIR=~/path/to/commands
```

Run the Docker container (see `compose.yaml`):

```shell
# No authentication
task up
# Static token "local-token"
task up:token
# OIDC with a local Dex (user admin@example.com, password "password")
task up:oidc
# Stop it
task down
```

Editing a file in the rules or commands directory reloads them in the running
container.

### Claude Code

```shell
# No authentication
claude mcp add --transport http markdown http://localhost:8080/mcp
# Static token
claude mcp add --transport http markdown http://localhost:8080/mcp \
  --header 'Authorization: Bearer local-token'
# OIDC (then run /mcp in Claude Code to log in)
claude mcp add --transport http markdown http://localhost:8080/mcp \
  --client-id claude-code --callback-port 33418
```

### OpenCode

Add the server to the `opencode.json` file:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "markdown": {
        "type": "remote",
        "url": "http://localhost:8080/mcp",
        "oauth": false,
        "headers": {
          "Authorization": "Bearer local-token"
        }
      }
    }
  }
}
```

For OIDC, replace the `oauth` and `headers` fields by the following and run
`opencode mcp auth markdown`:

```json
"oauth": {
  "client_id": "opencode",
  "redirect_uri": "http://127.0.0.1:19876/callback"
}
```

## Docker image

```shell
docker build --build-arg VERSION=1.0.0 --tag mcp-markdown:1.0.0 .
docker run --rm --publish 8080:8080 \
  --volume "$PWD/examples/rules:/rules:ro" \
  --volume "$PWD/examples/commands:/commands:ro" \
  mcp-markdown:1.0.0
```

## Release

The image is built and published by the [shared
workflows](https://github.com/jtyr/shared-workflows):

- The `PR` workflow runs `pre-commit` (including the Go tests), checks that the
  pull request title follows [Conventional
  Commits](https://www.conventionalcommits.org/) and builds and scans the image
  for `linux/amd64` and `linux/arm64` without publishing it.
- The `Release` workflow runs when a pull request is merged into the `main`
  branch. It calculates the next version from the title of the pull request
  (`fix` bumps the patch version, `feat` the minor version and a breaking
  change the major version), publishes the image as
  `ghcr.io/<owner>/docker/mcp-markdown` with the tags `1.2.3`, `1.2`, `1` and
  `latest`, and creates the GitHub release. Other types (e.g. `chore`, `ci` or
  `docs`) don't create any release.

Renovate uses the `fix` type for updates of the Go modules and the base images
so they are released automatically.

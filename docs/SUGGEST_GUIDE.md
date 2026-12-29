# Rules file guide

`klaudiush suggest` writes the active rules where an agent reads them, so it follows them before a hook has to block it.

## Set up

Run this anywhere in the repository; the files go to its root:

```bash
klaudiush suggest
```

It writes `KLAUDIUSH.md` and adds this line to `AGENTS.md`, creating it when missing, and to `CLAUDE.md`, `CLAUDE.local.md`, `.claude/CLAUDE.md` and `GEMINI.md` when they exist:

```markdown
Follow the rules in @KLAUDIUSH.md before running commands or writing files.
```

A file that already mentions `@KLAUDIUSH.md` is not changed, and the rest of each file stays as it was.

Claude Code and Gemini CLI load the file through the `@` import.
Gemini CLI reads `GEMINI.md` by default, so create it before running `suggest`, or set `context.fileName` to `AGENTS.md`.
Codex does not expand it, so there the line is only an instruction to read the file, and the rules reach the agent when it does.

## Automatic refresh

Every hook run compares the hash in `KLAUDIUSH.md` with the current configuration and rewrites the file when they differ.
This applies only to a file `suggest` wrote on this machine: a cloned or pulled one is left alone until you run `suggest` there.
A new klaudiush version with different wording counts as a change.

- Only the generated `KLAUDIUSH.md` in the project root is refreshed.
- It describes the configuration seen from the root, so a `.klaudiush/config.toml` in a subdirectory is enforced there but not listed.
- A symlink that leads out of the project is ignored.
- A read-only file is reported in the hook message and never blocks.
- The include lines are not touched, so a removed one stays removed.

To stop the refresh, delete the first line of `KLAUDIUSH.md`.

`klaudiush suggest --check` exits 1 when the file is stale, for use in CI.
`--output` writes the file elsewhere without include lines or refresh, and never overwrites a file klaudiush did not generate.

## Before you commit the file

The content comes from the merged global and project configuration.
Global custom rules, protected paths and server names end up in the file.
Developers with different global configurations will rewrite a committed file back and forth.
In that case keep the file out of git.

Files outside the project, such as `~/.claude/CLAUDE.md`, are not refreshed.

## What is listed

Git commit, push, branch and pull request rules, linters, secrets, custom rules, the command-readability rules, and the protection, MCP trust and evidence guards when enabled.
Disabled validators are left out.
Overrides set with `klaudiush disable` are not reflected.

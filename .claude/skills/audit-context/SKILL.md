---
name: audit-context
description: >-
  Audits this repo's AI context (AGENTS.md, CLAUDE.md, AI_CONTEXT/, .claude/rules, skills and the ignore
  shields for Claude Code, Antigravity, Freebuff and OpenCode) for token bloat, duplicated rules, stale
  maps and unshielded heavy or secret files.
---

# AI Context Audit (Nexxauth / Nexxnotify)

Report a short pass/fail table with a concrete fix per failure. Use `wc`, `grep` and `ls`; never open the files being shielded.

1. **Size budgets**: `AGENTS.md` <= 100 lines; `CLAUDE.md` is only `@AGENTS.md` (`web/CLAUDE.md` adds pointers only); `AI_CONTEXT/PROJECT_MAP.md` <= 100, `ARCHITECTURE.md` <= 150, `CONVENTIONS.md` <= 80, `CURRENT_WORK.md` <= 40 lines.
2. **One home per rule**: every rule lives in `AGENTS.md` or `AI_CONTEXT/` (the files every tool reads). `.claude/rules/*.md` only point there and each has `paths:` frontmatter. Flag any rule text repeated across these files.
3. **Maps are true**: every path named in `AI_CONTEXT/PROJECT_MAP.md` exists (`ls` them); every command in `AGENTS.md` §2 exists (`package.json` scripts, `build.gradle`, `Makefile` targets).
4. **Cache stability**: `CURRENT_WORK.md` is not `@`-imported anywhere and is listed in `.gitignore`.
5. **Shields agree**: `.ignore` (ripgrep search), `.freebuffignore`, `.claude/settings.json` and `opencode.json` all cover
   - build output and dependencies: `build/`, `.gradle/`, `web/.next/`, `node_modules/`, `bin/`, `test-results/`;
   - generated code: `web/openapi.json`, `web/src/types/generated/` (nexxauth); `internal/db/*.sql.go`, `models.go`, `db.go` are edit-denied (nexxnotify);
   - lockfiles (`*.lock`, `go.sum`), `uiplan/`, and secret files (`.env`, `.env.local`, `.env.prod`, `.env.local-backup`, `*.pem`, `*.key`);
   - while still allowing `.env.example` and `.env.prod.example` (OpenCode: an `allow` rule after the denies, since the last match wins).
6. **Skill sync**: `.agents/skills` is a symlink to `.claude/skills`, so Antigravity and Claude Code share the same skills.

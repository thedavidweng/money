# money

Local-first, self-hostable Go personal-finance CLI with an encrypted SQLite store, BYOK provider adapters, and Monarch-compatible CLI contracts.

- Run `mise run gate` before every push (`hk.pkl` enforces this on `pre-push`).
- Keep this single root `AGENTS.md`; never add `CLAUDE.md`, `GEMINI.md`, `.cursorrules`, `.windsurfrules`, or `.clinerules`.
- Standards baseline: `thedavidweng/home` (`docs/standards.md`).
- Domain terms & local config (`~/.money/config.yaml`, `~/.money/.env`, explicit `env:` secret references): see [GLOSSARY.md](GLOSSARY.md).
- Local guides: [engineering](docs/agents/engineering.md) · [testing](docs/agents/testing.md) · [workflow](docs/agents/workflow.md) · [donors](docs/agents/donors.md).
- Skills (reference only; install project-level via `npx skills add <pkg> -a codex`): `mattpocock/skills` (engineering/review), `emilkowalski/skills` (design/UI/motion), `thedavidweng/skills` (maintenance).

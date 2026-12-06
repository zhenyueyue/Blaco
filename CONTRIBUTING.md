# Contributing to Blaco

Thank you for considering contributing to **Blaco**!

## Development Setup

Requirements:
- Go 1.24+
- Node.js 20+

```bash
# 1. Start the React dev server (with /api proxy to :8788)
cd web && npm install && npm run dev

# 2. In another terminal, build once (for go:embed) and run Go backend
make build && ./bin/blaco -addr :8788
```

## Verification Checklist

Before opening a Pull Request, please run:

```bash
make test
```

This verifies:
1. React TypeScript typechecking (`tsc -b`) and Vite production bundling.
2. Go unit tests and end-to-end Mock lifecycle integration tests (`go test -race ./...`).

## Design Principles

- **Low Memory First**: Keep the backend as a single zero-CGO Go binary with minimal dependencies and bounded memory usage.
- **Zero-Config UX**: Users on VPS, NAS, and local computers should be able to launch Blaco with a single command and no manual `.env` gymnastics.
- **Safe by Default**: Never burn Colab Compute Units unexpectedly; keep Mock mode as the default offline fallback and preserve idle auto-destroy guardrails.

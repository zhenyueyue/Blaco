# Security Policy

## Credential Protection

- Blaco generates a random 32-byte `AES-256-GCM` master key (`data/secret.key`, permissions `0600`) on first startup unless `BLACO_ENCRYPTION_KEY` is provided.
- Google OAuth2 Web Client credentials and user refresh tokens are encrypted at rest inside `data/blaco.db`.
- **Never commit** `data/`, `secret.key`, `blaco.db`, or `client_secret*.json` to any repository.
- When exposing Blaco to the public internet on a VPS or NAS, place it behind a TLS reverse proxy (such as Caddy or Nginx) and set `BLACO_PUBLIC_URL=https://your-domain`.

## Reporting a Vulnerability

If you discover a security vulnerability, please open a private security advisory on GitHub rather than posting exploit details in a public issue.

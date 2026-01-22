# Quill

> Decentralized P2P messenger with E2E encryption

## Architecture

- **Core:** Distributed cluster for signaling and relay
- **Clients:** TUI, Desktop (Wails)
- **Transport:** QUIC
- **Encryption:** TLS to core + E2E between clients

See [docs/PROJECT.md](docs/PROJECT.md) for details.

## Quick Start

```bash
# Generate protobuf
make proto

# Run core (dev)
go run ./cmd/quill-core

# Run TUI client
go run ./cmd/quill-tui
```

## Development

```bash
make test
make lint
make build
```

## License

MIT
# quill

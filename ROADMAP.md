# Roadmap

Open ideas, not yet scheduled. Implemented features are documented in [docs/](docs/README.md).

## Secret rotation

- Evaluate what Vault/OpenBao could offer for secret rotation. Strangle currently
  implements versioned, self-rotating secrets in its own database (see
  [docs/developpement/005-secret-rotation.md](docs/developpement/005-secret-rotation.md));
  the question is whether a Vault/OpenBao backend could replace or complement it.
- Look at possible integrations with external rotation tooling.

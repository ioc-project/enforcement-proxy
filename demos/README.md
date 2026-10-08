# Executable demos

- [Docker Compose](docker-compose/README.md): the current runnable demo profiles.
- [Kubernetes](k8s/README.md): reserved for future Kubernetes demos; not implemented yet.
- [Shared fixtures](shared/README.md): Fake CE, bootstrap, OTel publication and OXP client.

Execution modes share the fixtures in `shared/`. Adapter and transport choices remain
within each demo profile rather than defining the top-level directory layout.

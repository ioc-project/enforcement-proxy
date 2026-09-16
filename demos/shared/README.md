# Shared local-demo components

This directory owns components reused by both local OpenMic demos:

- `fake-ce`: deterministic CASA-compatible CE registered through the real CFN
  API while GAT is unavailable.
- `bootstrap`: creates the demo MAS and associates the Fake CE.
- `verifier`: common polling and audit assertions.

The SRE and Financial Assistant compose overlays reference these components;
their scenario-specific agents, UI, and routing remain in sibling directories.

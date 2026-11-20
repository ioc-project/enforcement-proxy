<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# SHADi Sender Verifier

Reusable sender authorization using unmodified upstream SHADi's public
`AgentVerifier`. A trusted host binds one verifier to an activity reference and
installs it on its outgoing A2A channel. Python business logic has no policy SDK.

The host supplies a previously published activity reference. The verifier
captures the distinct active SHADi send span and submits metadata only over mTLS.
Only an explicit, correlated allow permits the caller to invoke its transport.
The backend-issued authorization record ID links subsequent sender observations.

One bounded worker owns a reusable HTTPS client. Queue wait is inside the total
deadline; errors, saturation and late approvals fail closed. No receiver gate,
MLS decryption hook, content publication or OXP query is implemented here.

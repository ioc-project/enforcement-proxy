<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# How to Contribute

Thanks for your interest in contributing to IoC Enforcement Proxy! Here are a few
general guidelines on contributing and reporting bugs that we ask you to review.
Following these guidelines helps to communicate that you respect the time of the
contributors managing and developing this open source project. In return, they
should reciprocate that respect in addressing your issue, assessing changes, and
helping you finalize your pull requests. In that spirit of mutual respect, we
endeavor to review incoming issues and pull requests within 10 days, and will
close any lingering issues or pull requests after 60 days of inactivity.

Please note that all of your interactions in the project are subject to our
[Code of Conduct](CODE_OF_CONDUCT.md). This includes creation of issues or pull
requests, commenting on issues or pull requests, and extends to all interactions
in any real-time space e.g., Slack, Discord, etc.

## Reporting Issues

Before reporting a new issue, please ensure that the issue was not already
reported or fixed by searching through our [issues
list](https://github.com/ioc-project/enforcement-proxy/issues).

When creating a new issue, please be sure to include a **title and clear
description**, as much relevant information as possible, and, if possible, a
test case.

**If you discover a security bug, please do not report it through GitHub.
Instead, please see security procedures in [SECURITY.md](SECURITY.md).**

## Sending Pull Requests

Before sending a new pull request, take a look at existing pull requests and
issues to see if the proposed change or fix has been discussed in the past, or
if the change was already implemented but not yet released.

We expect new pull requests to include tests for any affected behavior, and, as
we follow semantic versioning, we may reserve breaking changes until the next
major version release.

### License headers

Every first-party source, script and build file starts with this header, written
in the file's comment syntax:

```text
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
```

New files get it from [addlicense](https://github.com/google/addlicense), run through
[pre-commit](https://pre-commit.com). Install the hooks once per clone:

```sh
sh scripts/beads/install-beads-hooks.sh
```

The repository hooks run pre-commit checks and verify the Beads snapshot; follow
[Beads synchronization](docs/README.md#beads-synchronization) before installing them.

`make license-headers` adds missing headers to all tracked files, and CI runs the same
check on every pull request. Vendored, generated, documentation and Helm template files
are excluded in [`.pre-commit-config.yaml`](.pre-commit-config.yaml).

## Other Ways to Contribute

We welcome anyone that wants to contribute to IoC Enforcement Proxy to triage and
reply to open issues to help troubleshoot and fix existing bugs. Here is what
you can do:

- Help ensure that existing issues follows the recommendations from the
  _[Reporting Issues](#reporting-issues)_ section, providing feedback to the
  issue's author on what might be missing.
- Review existing pull requests, and testing patches against real existing
  applications that use IoC Enforcement Proxy.
- Write a test, or add a missing test case to an existing test.

Thanks again for your interest on contributing to IoC Enforcement Proxy!

:heart:

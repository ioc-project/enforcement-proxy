---
hide:
  - toc
---

<div class="ioc-hero" markdown>
<div class="ioc-eyebrow">INTERNET OF COGNITION / DEVELOPER TOOLING</div>

# Your agents.<br>Your infrastructure.<br><span>One setup flow.</span>

Connect your instrumented MAS to an existing CF. Choose an adapter, identify the workloads and supply canonical IDs or a new registration.

[Get started →](guide/installation.md){ .md-button .md-button--primary }
[Existing Python apps](guide/python-quickstart.md){ .md-button }
[Native OpenShell](guide/openshell.md){ .md-button }
[Explore the CLI](reference/cli.md){ .md-button }

<div class="ioc-pills"><span>Python 3.10+</span><span>Envoy + OpenShell</span><span>Compose + Kubernetes</span></div>
</div>

[Python, LangChain and LangGraph examples](guide/python-examples.md) ·
[Advanced Python onboarding](guide/python-advanced.md)

## Start with your MAS

Install the CLI, then let the assistant collect your choices. Published images
and bundled deployment resources let setup run without external source checkouts.
Keep your native application files, workload mappings and credentials ready.

=== "Interactive setup"

    ```sh
    ioc-proxy-cli init
    ioc-proxy-cli doctor
    ioc-proxy-cli compatibility
    ioc-proxy-cli plan
    ioc-proxy-cli up
    ```

=== "Compose inputs"

    ```sh
    ioc-proxy-cli init --non-interactive \
      --name travel --adapter envoy --infra docker-compose \
      --cf-address cfn.example.org:9003 \
      --mas existing --identity-file identities.yaml \
      --env-file runtime.env --compose-file compose.yaml --project travel
    ```

=== "Kubernetes inputs"

    ```sh
    ioc-proxy-cli init --non-interactive \
      --name travel --adapter envoy --infra kubernetes \
      --platform external --mas existing --identity-file identities.yaml \
      --values-file proxy-values.yaml
    ```

    Set the intended context, namespaces and release in the generated configuration.
    Supply the adapter's cluster prerequisites before `up`.

## From configuration to activation

<div class="grid cards" markdown>

- **01 · Configure**

    Choose your adapter and infrastructure. Supply native MAS files or existing workloads and registered identities or registration inputs.

    [Prepare your installation →](guide/configuration.md)

- **02 · Preview**

    Run `doctor`, inspect application connections with `compatibility`, then preview operations with `plan`. Kubernetes compatibility accepts rendered manifests with `--input-file`.

    [Understand the lifecycle →](guide/lifecycle.md)

- **03 · Activate**

    Run `up` to apply the selected integration and wait for current bindings and grants. Validate application enforcement with your MAS's tools.

    [Check infrastructure requirements →](guide/infrastructure.md)

</div>

## Your deployment choices

| Your decision | Setup inputs |
| :--- | :--- |
| **Existing MAS or registration** | Complete canonical identities or a registration manifest with exact workload references. |
| **Envoy or OpenShell** | Qualified images and the adapter's runtime, transport and cluster prerequisites. |
| **Compose or Kubernetes** | Your native Compose files or deployed Kubernetes workloads and proxy values. Minikube is optional. |
| **External CF** | A reachable enforcement endpoint. Registration also needs management access and a bound workspace. |
| **Optional CE association** | An online CE, or leave associations to the CF owner. |

!!! info "Check the prerequisites"
    Docker, kubectl/Helm, registry access and your selected adapter's infrastructure remain environment inputs. A successful offline check or a running Pod does not establish live enforcement.

<div class="ioc-bottom" markdown>
**Keep your application yours.** Supply its native deployment and supported transport integration. Save reusable selections in your own declarative YAML file when useful.

[Configure your MAS →](guide/mas-setup.md)
</div>

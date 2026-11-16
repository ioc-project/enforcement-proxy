---
hide:
  - toc
---

!!! info "Imported package contract"
    This CLI contains a pinned runtime snapshot from the standalone setup repository.
    See the [import baseline](guide/import-baseline.md) before using it with current
    proxy main, which has since moved to CFN-only audit and added OpenShell on Kubernetes.

<div class="ioc-hero" markdown>
<div class="ioc-eyebrow">INTERNET OF COGNITION / DEVELOPER TOOLING</div>

# Your agents.<br>Your infrastructure.<br><span>One setup flow.</span>

Bring a multi-agent system into IoC Scaling. Choose an enforcement adapter, connect your platform, and go from configuration to a running integration with a single CLI.

[Get started →](guide/installation.md){ .md-button .md-button--primary }
[Explore the CLI](reference/cli.md){ .md-button }

<div class="ioc-pills"><span>Python 3.10+</span><span>Envoy + SHADi + OpenShell</span><span>Compose + Kubernetes</span></div>
</div>

## Choose your NOA setup

Have the NOA application checkout ready. Choose your adapter and infrastructure,
then copy the command. The assistant collects missing inputs; `init` does not start services.

=== "Envoy · Compose"

    ```sh
    ioc-scaling --config noa-setup.yaml init --profile noa \
      --source /path/to/ioc-scaling-enforcement-proxy \
      --adapter envoy --infra docker-compose
    ```

=== "Envoy · Minikube"

    ```sh
    ioc-scaling --config noa-setup.yaml init --profile noa \
      --source /path/to/ioc-scaling-enforcement-proxy \
      --adapter envoy --infra kubernetes
    ```

=== "SHADi · Compose"

    ```sh
    ioc-scaling --config noa-setup.yaml init --profile noa \
      --source /path/to/ioc-scaling-enforcement-proxy \
      --adapter shadi --infra docker-compose
    ```

=== "SHADi · Minikube"

    ```sh
    ioc-scaling --config noa-setup.yaml init --profile noa \
      --source /path/to/ioc-scaling-enforcement-proxy \
      --adapter shadi --infra kubernetes
    ```

=== "OpenShell · Compose"

    ```sh
    ioc-scaling --config noa-setup.yaml init --profile noa \
      --source /path/to/ioc-scaling-enforcement-proxy \
      --adapter openshell --infra docker-compose --mas register
    ```

## A clear path from configuration to activation

<div class="grid cards" markdown>

- **01 · Configure**

    Choose the application profile, adapter and infrastructure. Import the inputs you already own.

    [Prepare your installation →](guide/configuration.md)

- **02 · Preview**

    Inspect prerequisites with `doctor` and review the steps with `plan` before applying them.

    [Understand the lifecycle →](guide/lifecycle.md)

- **03 · Activate**

    Run `up` to execute the selected integration. For NOA, run `verify` separately for the enforcement campaign.

    [Start the NOA integration →](guide/noa.md)

</div>

## Built around the choices you already made

| Your decision | The CLI adapts |
| :--- | :--- |
| **An existing MAS or a new one** | Supply complete registered identities or let the helper register the declared members. |
| **Envoy, SHADi or OpenShell** | Choose Envoy/SHADi on Compose or Kubernetes, or OpenShell on Compose. |
| **Your CF/OXP or a managed stack** | Connect an existing platform or provision the selected native recipe. |
| **A Cognition Engine, when needed** | Keep CE management optional; generic configurations support existing, demo and custom CEs. |

!!! info "Choose the right integration"
    The ready NOA profile targets local Compose and Minikube with the native demo's service names. For another MAS or an existing Kubernetes cluster, use a native application profile or generic configuration.

<div class="ioc-bottom" markdown>
**Start with your application.** Keep native deployment recipes, policies and workload facts in their owning repository. Let the setup package handle the integration.

[Integrate another MAS →](guide/application-profiles.md)
</div>

# Run the Support Desk Agents on agent-sandbox

This guide walks you through running the two agents of the support desk in sandboxes of [agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox), the Kubernetes SIG Apps project, on the OpenChoreo cluster of the [main guide](../openchoreo/README.md). In the main guide each agent is a Deployment. Here a `SandboxWarmPool` keeps each agent's sandboxes, and each sandbox is a pod with a workspace volume of its own.

The agents are the ones of the main guide: the same code, the same images that OpenChoreo builds, and the same prompts, model, tools and skills. Only the AgentType differs (`agent-sandbox`). So this folder has no code, only the type, a ClusterRole, the two Agents on that type and a build of each. The rest of the support desk (Gitea, Lago, the MCP servers, the `openrouter` Resource and the console) is the one of the main guide.

It needs OpenChoreo with the agent kinds (`Agent`, `AgentType`), which are on the `feat/agent-kinds` branch. It was tested with agent-sandbox v1.0.12.

## Table of Contents

- [What Is Different](#what-is-different)
- [How the Agents Run on agent-sandbox](#how-the-agents-run-on-agent-sandbox)
- [Prerequisites](#prerequisites)
- [Deploy](#deploy)
- [Try It Out](#try-it-out)
- [Folder Layout](#folder-layout)
- [Known Limits](#known-limits)
- [Clean Up](#clean-up)

---

## What Is Different

| | Deployment variant | agent-sandbox variant |
|---|---|---|
| Where an agent runs | The pods of a Deployment | The sandboxes of a SandboxWarmPool, one pod each |
| AgentType | `support-desk-agent` | `agent-sandbox` |
| What tells OpenChoreo that an agent is ready | The Deployment | The pool, through the type's `readyWhen` |
| Where the agent can write | `/tmp` | `/tmp`, and a workspace volume per sandbox at `/workspace` |
| What isolates an agent from the node | The node's default runtime | The RuntimeClass of the environment (e.g., gVisor or Kata Containers), when you set one |
| How a release reaches the agent | A rolling update | The pool replaces every sandbox at once |
| The agents' code, images, prompts and skills | `/agents`, built by OpenChoreo | The same |
| The model | The `openrouter` Resource | The same |
| How a caller reaches an agent | The agent's Service | The same |

Compare `openchoreo/agents/support-triage.yaml` here with [the one of the main guide](../openchoreo/agents/support-triage.yaml). The Agent names another type, and its binding has the settings of that type. Nothing else changes.

To run the agents on kagent instead, where every conversation gets a sandbox of its own, see [kagent/README.md](../kagent/README.md).

---

## How the Agents Run on agent-sandbox

`agent-sandbox` (in `openchoreo/platform/agent-type.yaml`) renders what `support-desk-agent` renders, with two agent-sandbox objects in place of the Deployment. The controller of agent-sandbox makes the rest from them:

| OpenChoreo applies | agent-sandbox creates from it |
|---|---|
| `SandboxTemplate` - The agent's pod: image, env vars, prompt, model, skills and the claim template of the workspace | Nothing by itself |
| `SandboxWarmPool` - `replicas` sandboxes of that template | A `Sandbox` per replica, and for each one a pod of the same name and the volume claim `workspace-<sandbox>` |
| `Service`, named after the agent | Nothing. It selects the pods of the agent's sandboxes |

The pods carry the labels that OpenChoreo gives an agent's pods, so the agent's Service and the network policies that OpenChoreo applies to the project select them as they select a Deployment's pods. agent-sandbox's own network policy is off for these sandboxes. It admits only agent-sandbox's router and points the pod's DNS at public resolvers, so the agents could not reach their tools.

**Why a pool, and not a Sandbox per agent:**

- **A running Sandbox keeps its pod** - A change to its pod template takes effect only when the pod is next created, so a new release would not reach the agent.
- **A claimed sandbox is never replaced** - So a `SandboxClaim` per agent has the same problem.
- **A pool replaces its sandboxes** - With the update strategy `Recreate`, the pool deletes its sandboxes when the template changes, and creates new ones from it. Nothing claims these sandboxes, so they stay in the pool and serve the agent's requests.

**How a call flows:**

1. The console calls support-triage at its Service (`http://support-triage:8001`), which sends the call to the pod of a sandbox.
2. support-triage calls gitea-mcp, and billing-agent for a billing ticket, at the addresses that its `tools` resolve. billing-agent's address is its own Service, in front of its sandbox.
3. The agents call OpenRouter with the key that the `openrouter` Resource copies into a Secret, as in the main guide.

**How a change reaches the sandboxes:**

- **A new image, a new prompt or a new skill** - The Agent cuts a release, the template changes, and the pool replaces the sandboxes.
- **A new model** - The model is an output of the `openrouter` Resource, which reaches the pod as an env var in its spec. So a new model changes the templates of both agents, and the pool replaces their sandboxes.
- **A setting of the environment** - `workspaceSize`, `resources`, `runtimeClassName` and `telemetry` change the template as well. An env var that the binding overrides is different, as it reaches the pod through a ConfigMap whose name stays the same. A pool replaces a sandbox only when the template changes, so the type puts a hash of the prompt and of the workload's plain env vars and files into the pod, as `AGENT_CONFIG_HASH`. OpenChoreo does the same for a Deployment with an annotation.
- **`replicas`** - The pool adds or deletes sandboxes. The others keep running.

**What happens to a sandbox that fails:**

- **In the first 5 minutes after its pod is scheduled** - The kubelet restarts the agent's container in the same pod, with the same workspace, and the pool waits for it.
- **After that** - The pool takes a sandbox that is not ready as stuck, deletes it and creates a new one, with an empty workspace. 5 minutes is the grace period of agent-sandbox's controller (`--sandbox-warm-pool-readiness-grace-period`).

Credentials flow as in the main guide: the agents hold only the OpenRouter key, and gitea-mcp and lago-mcp act with their own tokens.

---

## Prerequisites

Before you begin, ensure you have:

- The cluster, the tools and the `.env` of the main guide's [Prerequisites](../openchoreo/README.md#prerequisites)
- A default StorageClass for the workspace volumes. k3d and kind both come with one (`kubectl get storageclass`).
- Access to GitHub's release downloads from your machine and to `registry.k8s.io` from the cluster, for agent-sandbox's manifest and its controller image

A RuntimeClass is optional. k3d and kind have none, and the sandboxes then run on the node's default runtime. See [Try It Out](#try-it-out) for how to set one.

---

## Deploy

Run the commands from the root of this repository, in one shell, with `.env` loaded as in the main guide:

```bash
set -a; . ./.env; set +a
```

> [!IMPORTANT]
> If kagent is installed on the cluster, it has kinds named `Agent` and `SandboxTemplate` of its own. The commands below use the full names for that reason (e.g., `agents.openchoreo.dev` and `sandboxtemplates.extensions.agents.x-k8s.io`).

### Step 1: Install agent-sandbox

Apply the manifest of the release, which has the core controller and its extensions:

```bash
kubectl apply -f https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v1.0.12/sandbox-with-extensions.yaml
kubectl rollout status deployment/agent-sandbox-controller -n agent-sandbox-system --timeout=5m
```

**What gets installed:**

- **The controller** (namespace `agent-sandbox-system`) - One Deployment, which runs with `--extensions`.
- **Four kinds** - `Sandbox` (group `agents.x-k8s.io`), and `SandboxTemplate`, `SandboxWarmPool` and `SandboxClaim` (group `extensions.agents.x-k8s.io`). This guide does not use `SandboxClaim`.

Check the result:

```bash
kubectl get pods -n agent-sandbox-system
kubectl get crd | grep agents.x-k8s.io
```

You should see one pod `Running` and four kinds.

### Step 2: Apply the Platform Kinds

```bash
kubectl apply -f openchoreo/platform/
kubectl apply -f agent-sandbox/openchoreo/platform/
```

The first command is Step 3 of the main guide. It has the `a2a-http` EndpointType and the `llm-model` ResourceType, which this variant uses as well. The second adds the following:

- **`agent-sandbox` (AgentType)** - Runs an agent in sandboxes of agent-sandbox. See [How the Agents Run on agent-sandbox](#how-the-agents-run-on-agent-sandbox).
- **A ClusterRole for OpenChoreo's cluster agent** - The cluster agent applies a release to the data plane, and its own ClusterRole lists kinds one by one. This one lets it apply `SandboxTemplate` and `SandboxWarmPool`, and read `Sandbox` and `SandboxClaim`. It is the one cluster-wide object of this variant, besides agent-sandbox itself.

Then let the portal find the agents' sandboxes. The portal's resource tree starts from the objects that OpenChoreo applies, and finds their children by the rules of the OpenChoreo API server. Its built-in rules know a Deployment's pods, but not a pool's sandboxes, so the tree of an agent would stop at its pool, and the portal could not show the agent's logs. `agent-sandbox/openchoreo/control-plane-values.yaml` adds a rule that walks from a pool to its sandboxes, and from each sandbox to its pod and its workspace claim.

Add the file to the values that the control plane runs with. Run the upgrade with the chart that the cluster was installed from, which is in your checkout of OpenChoreo on `feat/agent-kinds`:

```bash
OPENCHOREO_DIR=<your checkout of OpenChoreo>
helm upgrade openchoreo-control-plane "$OPENCHOREO_DIR/install/helm/openchoreo-control-plane" \
  -n openchoreo-control-plane \
  -f <(helm get values openchoreo-control-plane -n openchoreo-control-plane -o yaml) \
  -f agent-sandbox/openchoreo/control-plane-values.yaml
kubectl rollout status deployment/openchoreo-api -n openchoreo-control-plane --timeout=5m
```

The upgrade changes only the config of the OpenChoreo API server, which restarts with the rule. If you do not use the portal, you can skip it.

### Step 3: Deploy the Rest of the Support Desk

This variant needs everything of the main guide except its two Agents. What you do here depends on what the cluster has.

**Nothing of the support desk yet:** Follow the following steps of the main guide, and skip its Step 7, which deploys the agents as Deployments:

- **[Step 1](../openchoreo/README.md#step-1-store-the-secrets-in-openbao)** and **[Step 2](../openchoreo/README.md#step-2-push-the-skill-images)** - The secrets and the skill images
- **[Step 4](../openchoreo/README.md#step-4-create-the-project)** - The project
- **[Step 5](../openchoreo/README.md#step-5-deploy-lago-gitea-and-the-mcp-servers)** - Lago, Gitea, the two MCP servers and the `openrouter` Resource
- **[Step 6](../openchoreo/README.md#step-6-seed-gitea-and-lago)** - The seed, which also gives gitea-mcp its token
- **[Step 8](../openchoreo/README.md#step-8-deploy-and-build-the-console)** - The console

> [!NOTE]
> If you deployed the support desk on this cluster before, restart `gitea-mcp` after the seed. OpenBao still has the old Gitea tokens, and `gitea-mcp` starts with one of them before the seed writes the new one. It reads the token once, so a triage then fails with `401 invalid username, password or token`:
>
> ```bash
> kubectl rollout restart deployment -n "$NS" -l openchoreo.dev/component=gitea-mcp
> ```

**The Deployment variant is running:** An Agent's type cannot change, so delete the two Agents. Deleting an Agent deletes its bindings, its releases and its Workload, and with them its Deployment. Its Endpoint goes as well, but only after the Agent is gone, so wait for the Endpoints too. An Endpoint that you apply again before that is deleted with the old Agent:

```bash
kubectl delete agents.openchoreo.dev billing-agent support-triage -n default
kubectl wait --for=delete endpoints.openchoreo.dev/billing-agent-a2a \
  endpoints.openchoreo.dev/support-triage-a2a -n default --timeout=5m
```

The builds of the main guide can stay, as Step 4 starts builds of its own.

**The kagent variant is running:** The two variants use the same names for the project, the Agents and the `llm-model` ResourceType, with other contents. So remove the kagent variant first, as its [Clean Up](../kagent/README.md#clean-up) section says, and then follow **Nothing of the support desk yet**. kagent can stay installed.

In every case, keep the name of the project's namespace in the data plane, and make sure that both MCP servers and the `openrouter` Resource are ready, as the agents wait for them:

```bash
NS=$(kubectl get namespace \
  -l openchoreo.dev/namespace=default,openchoreo.dev/project=support-desk,openchoreo.dev/environment=development \
  -o jsonpath='{.items[0].metadata.name}')
echo "$NS"
kubectl wait --for=condition=Ready releasebinding/gitea-mcp-development releasebinding/lago-mcp-development \
  resourcereleasebinding/openrouter-development -n default --timeout=10m
```

### Step 4: Deploy and Build the Agents

Apply the two Agents. Each file applies the Agent's binding in `development` first, with the settings of `agent-sandbox`, then the Agent, and then the Endpoint for the agent's A2A endpoint:

```bash
kubectl apply -f agent-sandbox/openchoreo/agents/billing-agent.yaml \
  -f agent-sandbox/openchoreo/agents/support-triage.yaml
```

The Agents are not ready yet, with the reason `AwaitingBuild`. Start their builds, one at a time. Two builds at once can take all the CPU of a local cluster, and its API server then stops answering until they finish.

The files in `agent-sandbox/openchoreo/build/` are the builds of the main guide under other names, as a WorkflowRun runs once and the cluster may have the main guide's runs. If you deployed this variant before, the first command deletes its earlier runs, so that the builds start again:

```bash
kubectl delete -f agent-sandbox/openchoreo/build/ --ignore-not-found
kubectl apply -f agent-sandbox/openchoreo/build/billing-agent-build.yaml
kubectl wait --for=condition=WorkflowCompleted workflowrun/billing-agent-build-sandbox-01 -n default --timeout=20m
kubectl apply -f agent-sandbox/openchoreo/build/support-triage-build.yaml
kubectl wait --for=condition=WorkflowCompleted workflowrun/support-triage-build-sandbox-01 -n default --timeout=20m
```

`WorkflowCompleted` turns true when a build ends, whether it succeeds or fails. Check that both builds succeeded, and wait for the agents:

```bash
kubectl get workflowruns -n default -l openchoreo.dev/agent
kubectl wait --for=condition=Ready agents.openchoreo.dev/billing-agent \
  agents.openchoreo.dev/support-triage -n default --timeout=10m
kubectl wait --for=condition=Ready agentreleasebinding/billing-agent-development \
  agentreleasebinding/support-triage-development -n default --timeout=10m
```

Once a build writes the Workload, the Agent cuts a release and binds it to `development`. OpenChoreo applies the template and the pool, and agent-sandbox starts a sandbox for each agent.

> [!TIP]
> While a sandbox starts, the binding's `ResourcesReady` condition is `False` with the reason `ReadyWhenNotMet`. OpenChoreo reads the pool's status from the data plane about once a minute, so a binding can stay not ready for a minute after its sandbox is. A binding that stays not ready says why in its conditions (`kubectl describe agentreleasebinding billing-agent-development -n default`). If a pod stays `Pending`, look at its volume claim first (`kubectl get pvc -n "$NS"`).

Each binding reports the address of its agent's Service, the same address as with the Deployment variant. support-triage reaches billing-agent there:

```bash
kubectl get agentreleasebindings -n default \
  -o custom-columns='BINDING:.metadata.name,HOST:.status.endpoints[0].serviceURL.host,PORT:.status.endpoints[0].serviceURL.port'
```

### Step 5: Look at the Sandboxes

Look at what `agent-sandbox` rendered:

```bash
kubectl get sandboxtemplates.extensions.agents.x-k8s.io,sandboxwarmpools.extensions.agents.x-k8s.io -n "$NS"
```

Each agent has one template and one pool of the same name, and each pool shows `1` under both `READY` and `DESIRED`.

Then look at what agent-sandbox created from the pools:

```bash
kubectl get sandboxes.agents.x-k8s.io -n "$NS"
kubectl get pods -n "$NS" -l 'openchoreo.dev/agent in (support-triage,billing-agent)'
kubectl get pvc -n "$NS" | grep workspace-
```

Each agent has one sandbox, named after its pool with a suffix, a pod of the same name and a bound claim named `workspace-<sandbox>`. With the rule of Step 2, the **Deploy** tab of each agent in the portal shows them under the pool as well, with the pod's logs.

The console needs no change. Its Workload calls support-triage at `http://support-triage:8001`, which is the Service that `agent-sandbox` renders as well.

That's it! The support desk now triages with the agents in sandboxes.

---

## Try It Out

Open the console at http://http-desk-console-development-default-1f3c1113.openchoreoapis.localhost:19080, pick a ticket and click **Triage with AI**, as in the main guide.

You can also triage from the terminal, with the `ask` client through a port-forward to support-triage's Service:

```bash
kubectl port-forward -n "$NS" svc/support-triage 18000:8001 >/dev/null &
go run ./tools/ask -agent http://localhost:18000 "Triage ticket #1."
```

In a second terminal, follow what the agents do (set `NS` there as in Step 3):

```bash
kubectl logs -f -n "$NS" -l 'openchoreo.dev/agent in (support-triage,billing-agent)' \
  --prefix --max-log-requests 4 --tail 20
```

### Watch a Change Replace a Sandbox

Watch the sandboxes in one terminal:

```bash
kubectl get sandboxes.agents.x-k8s.io -n "$NS" -w
```

In another, give support-triage a larger workspace. Change `workspaceSize` to `2Gi` in the binding of `agent-sandbox/openchoreo/agents/support-triage.yaml`, and apply the file again:

```bash
kubectl apply -f agent-sandbox/openchoreo/agents/support-triage.yaml
```

The pool deletes support-triage's sandbox and creates a new one within a few seconds, with a new, empty workspace of `2Gi` (`kubectl get pvc -n "$NS"`). The agent does not answer until the new sandbox is ready. A new release and a new model replace the sandboxes in the same way.

### Change the Settings of the Type

`agent-sandbox` takes the following per environment, under `agentTypeEnvironmentConfigs` in each Agent's binding:

| Setting | Default | What it does |
|---|---|---|
| `replicas` | `1` | The number of sandboxes. `0` stops the agent and deletes its sandboxes with their workspaces |
| `workspaceSize` | `1Gi` | The size of the workspace volume of each sandbox |
| `runtimeClassName` | none | The RuntimeClass of the sandboxes (e.g., `gvisor` or `kata-qemu`) |
| `resources` | 100m and 128Mi requested, 1 CPU and 512Mi at most | The CPU and memory of the agent's container |
| `imagePullPolicy` | `IfNotPresent` | When the node pulls the agent's image |
| `telemetry.enabled` | `true` | Sends the agent's traces to the observability plane of the environment, when it has one |
| `telemetry.captureContent` | `false` | Records prompts, replies and tool arguments on the spans. It is off by default, as everyone who can view the traces of the project can read them |
| `telemetry.otlpEndpoint` | The collector of the observability plane, on port 4318 | The OTLP over HTTP endpoint of the collector |

The `telemetry` settings are the ones of `support-desk-agent`. See [How the Agents Send Traces](../openchoreo/README.md#how-the-agents-send-traces) in the main guide.

To isolate the sandboxes from the node, install a sandbox runtime with its RuntimeClass on the cluster (e.g., gVisor), and name the class in `runtimeClassName`. The pool then replaces the sandboxes with ones on that runtime.

Check the state of the agents on both sides:

```bash
kubectl get agents.openchoreo.dev,agentreleasebindings,workflowruns -n default
kubectl get sandboxwarmpools.extensions.agents.x-k8s.io,sandboxes.agents.x-k8s.io -n "$NS"
```

---

## Folder Layout

```
agent-sandbox/
└── openchoreo/
    ├── platform/                   the AgentType and the cluster agent's ClusterRole
    ├── agents/                     the two Agents, each with its binding in development and its A2A Endpoint
    ├── build/                      a build of each agent
    └── control-plane-values.yaml   the resource tree rule for the control plane's Helm chart
```

The agents' code, Dockerfiles and workload descriptors are in `/agents`, as this variant shares them with the main guide. The builds in `build/` are the ones of `/openchoreo/build` under other names.

---

## Known Limits

- **Releases** - A pool has no rolling update. A release, or a change to a setting, replaces every sandbox of the agent at once, and the agent is down until a new sandbox is ready.
- **Readiness after a change** - The pool reports how many of its sandboxes are ready, and not which template they run. So right after a change the agent can still count as ready for a moment, until the pool deletes the old sandboxes.
- **Workspace** - A workspace lives as long as its sandbox. A release, a scale-down and a sandbox that fails after its first 5 minutes all cost it. Treat it as scratch space, not as storage.
- **Workspace use** - The agents of the support desk do not write files, so their workspaces stay empty. The type has the workspace for agents that do (`AGENT_WORKSPACE_DIR`).
- **More than one replica** - The Service spreads requests over the sandboxes, so the next request of a conversation can reach another sandbox, with another workspace. The same holds for the Deployment variant, as the agents keep their sessions in memory.
- **Isolation** - Without a RuntimeClass, a sandbox isolates an agent no more than a Deployment's pod does.
- **Claims** - A `SandboxClaim` on an agent's pool would take a sandbox out of the pool. The pool no longer replaces it, and it would stay behind the agent's Service with its old release. So only OpenChoreo should write agent-sandbox objects in a project's namespace.
- **OpenChoreo's view of an agent** - The Sandboxes, their pods and their volume claims are created by agent-sandbox, so an agent's release lists only the template and the pool. The portal shows them, and the pods' logs, only with the rule of [Step 2](#step-2-apply-the-platform-kinds), as OpenChoreo's built-in rules know a Deployment's pods but not a pool's sandboxes.
- **Secrets** - A new value of a secret in OpenBao does not replace the sandboxes, as for a Deployment.
- **agent-sandbox upgrades** - The type names the API version `v1beta1` in its templates. When agent-sandbox changes it, the type changes, and the Agents do not.
- **Agent credentials and egress** - As in the main guide, the calls between the agents and to the MCP servers carry no credentials, and the type has no egress policy.

The limits of the main guide about builds, skills, the seed, the console and OpenRouter's free models apply here as well.

---

## Clean Up

Delete the agents first, then the builds, then the rest of the support desk as in the main guide:

```bash
kubectl delete -f agent-sandbox/openchoreo/agents/
kubectl delete -f agent-sandbox/openchoreo/build/ -f openchoreo/build/ --ignore-not-found
kubectl delete -f openchoreo/app/
```

Deleting an Agent deletes its template and its pool, and agent-sandbox then deletes the sandboxes with their workspaces. The platform kinds stay. Remove them with `kubectl delete -f agent-sandbox/openchoreo/platform/ -f openchoreo/platform/` if you no longer need them.

To remove agent-sandbox, delete the manifest that installed it:

```bash
kubectl delete -f https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v1.0.12/sandbox-with-extensions.yaml
```

The resource tree rule of Step 2 stays in the control plane's values. It does nothing without agent-sandbox, so you can leave it. To remove it, delete `openchoreoApi.config.resourceTree` from the values that `helm get values` prints, and run `helm upgrade` as in Step 2 with those values only.

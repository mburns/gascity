---
title: "Run Agents on Kubernetes"
description: Run some or all of a city's agents in pods, size them for builds and tests, and find out why a pod does not start.
---

A laptop runs out of CPU, memory and disk long before a city runs out of work.
Agents can run in Kubernetes pods instead, while the city, its orchestrator and
your own chat sessions stay where they are.

| You want | Set |
|---|---|
| Every agent in a pod | `provider = "k8s"` |
| Some agents in pods, the rest on this machine | `provider = "hybrid"` |

## Before you start

- **A kubeconfig context** that may create, list and delete pods and use
  `pods/exec` in one namespace. `contrib/k8s/controller-rbac.yaml` has the exact
  rules.
- **An agent image** the cluster can pull, with `gc`, `tmux`, `git` and your
  coding agent's CLI. `contrib/k8s/Dockerfile.agent` builds one. Add the
  compilers and tools your agents need: pods run as a normal user and cannot
  install system packages.
- **A bead store the pods can reach.** An agent in a pod claims and closes work
  over the network, so a Dolt server that listens only on your laptop does not
  work. Without a configured external endpoint, pods use
  `dolt.gc.svc.cluster.local`.
- **Credentials as Kubernetes Secrets.** Your machine's logins are not copied
  into pods.

## Send some agents to the cluster

```toml
# city.toml
[session]
provider = "hybrid"
remote_match = "k3s"        # sessions whose name contains this run remotely
startup_timeout = "3m"      # pulling an image and cloning a repo take time

[session.hybrid]
local = "tmux"              # the default
remote = "k8s"              # the default

[session.k8s]
namespace = "gc"
context = "my-cluster"
image = "registry.example.com/gc-worker:2026-12-01"
secret_env = [
  { name = "CLAUDE_CODE_OAUTH_TOKEN", secret = "worker-claude", key = "token" },
  { name = "GIT_TOKEN", secret = "worker-git", key = "token" },
]
```

`remote_match` is a plain substring of the *session name*. Session names contain
the agent's name, and an agent from an imported pack carries the import's name,
so a pack imported as `k3s` puts `k3s` in the name of every session it starts.
Choose a string that no local agent has: a match on a common word moves agents
you meant to keep.

`local` and `remote` take any runtime name: a builtin, or one a pack declares.
A name that does not exist is a config error.

A `GC_K8S_*` environment variable overrides its `[session.k8s]` key. Check the
orchestrator's environment when a change to `city.toml` seems to do nothing.

## Give each agent its own checkout

A pod starts with a copy of the city, not of your repository. Clone the
repository inside the pod, into a work directory under the city:

```toml
# agents/worker-pod/agent.toml
scope = "rig"
provider = "claude"
work_dir = "pods/{{.Rig}}/worker-pod"
pre_start = ["sh {{.CityRoot}}/scripts/checkout.sh {{.Rig}} {{.DefaultBranch}} {{.WorkDir}}"]
max_active_sessions = 1
```

- **Leave the work directory empty on your machine.** Its content is uploaded to
  the pod at every start, build output included.
- **`work_dir` must be inside the city**, also when the rig is somewhere else on
  your machine. An agent that works in such a rig directly has no directory in
  the pod, and its start is refused.
- **Check the checkout.** The session starts even when `pre_start` fails. Have
  the script leave no `.git` behind on failure, and tell the agent in its prompt
  to stop when there is none.
- **Push early.** Everything in a pod is gone when the pod is.

## Size pods for real work

The defaults, 2 CPUs and 4 GiB, suit an agent that reads and writes text. One
that compiles and runs tests needs more:

```toml
[session.k8s]
cpu_request = "500m"        # what the scheduler reserves
mem_request = "1Gi"
cpu_limit = "8"
mem_limit = "24Gi"
scratch_memory = "12Gi"
```

**`scratch_memory` keeps the workspace, the copy of the city and `/tmp` in
memory** instead of on the node's disk. Agents rebuild and retest all day, and a
few of them can write more than a terabyte a day, which wears out a consumer SSD.
The price is memory:

- Each of the three volumes may grow to `scratch_memory`, and what they hold
  counts toward `mem_limit` together with the agent's processes. A pod over its
  limit is killed.
- The scheduler only looks at requests. With low requests and high limits, make
  sure that the node has room for every pod that can run at once. Limit how many
  that is with `max_active_sessions`.

## Keep pod starts small

Every start uploads the city from the orchestrator to the pod. On a slow
connection a large city outlasts `startup_timeout`, and then no agent starts.

The city's own state (`.gc`, `.beads` and `.dolt-backup`) is never uploaded.
Leave out whatever else the pods do not use:

```toml
[session.k8s]
stage_exclude = [
  "node_modules",           # at any depth
  "/checkouts",             # only at the top of the city
]
```

To see what is large, run `du -sh .[!.]* * | sort -h` in the city directory.

## Changing settings

The orchestrator picks up a changed `city.toml` by itself. A change to
`[session.k8s]` or `[session.hybrid]` replaces the running session provider,
which **stops the sessions that provider runs**, local ones in a hybrid city
included. Their work stays assigned and resumes in new sessions, but anything
unpushed in a pod is lost. Make such changes when little is running.

## When a pod does not start

Look at the reason first:

```bash
gc supervisor logs | grep 'op=start'
kubectl -n gc get pods
kubectl -n gc describe pod <pod>
```

| What you see | Likely cause |
|---|---|
| Every pod fails after `gc init` in the pod | The city imports a pack by a path outside the city directory. The pod has only the city, so the import does not exist there. Copy the pack into the city, or import it from a Git URL. |
| Starts time out, more often on a bad connection | The upload is too large. See [Keep pod starts small](#keep-pod-starts-small). |
| `no container image` | Set `image`, or `GC_K8S_IMAGE`. |
| `CreateContainerConfigError` | A Secret or key that `secret_env` names does not exist, or the image has a named user instead of a numeric one. |
| `rig path … is outside controller City` | The agent works in the rig directory itself. Give it a `work_dir` inside the city. |
| The agent starts but has no repository | `pre_start` failed. Run the script by hand with `kubectl exec`. |
| `OOMKilled` | Builds, tests and scratch volumes together passed `mem_limit`. |
| Agents meant for the cluster run on your machine | The session name does not contain `remote_match`. Compare it with `gc session list`. |

One failing cause usually stops every pod, while local agents keep working, so a
city can look healthy and still finish much less than it should. Watch for
repeated start failures, not only for a stopped city.

## See also

- [Configuring an Agent](/guides/configuring-an-agent): how the runtime relates
  to harness, model, upstream and transport.
- [Authenticate a City to Beads Cloud](/guides/beads-cloud-credentials):
  bead store credentials for agents in pods.
- [Configuration reference](/reference/config): every `[session.k8s]` and
  `[session.hybrid]` key.

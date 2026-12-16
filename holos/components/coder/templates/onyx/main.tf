# The onyx template: one Coder workspace for Onyx (holos-run/onyx-foss), as one
# OnyxWorkspace in the workspace claim's namespace. KRO expands it into the
# workspace's pod, its home volume and its NetworkPolicy, from the
# ResourceGraphDefinition onyx-workspace (holos/components/coder/coder.cue), so
# this template holds no pod spec of its own. See docs/coder.md.
#
# Coder's built-in provisioner runs it in coderd's pod, as coderd's
# ServiceAccount, whose rights are OnyxWorkspace in the workspace namespace
# (the Role coder-provisioner), Secrets in the agent token namespace, which
# holds nothing else (coder-provisioner-agent-tokens), and reading CRDs, which
# kubernetes_manifest does when it plans (coder-provisioner-crds). The
# Kubernetes provider reads that ServiceAccount's token from the pod: it is
# given no configuration.
#
# Push it by hand (docs/coder.md, Pushing the template):
#
#   coder templates push onyx --directory holos/components/coder/templates/onyx --yes

terraform {
  required_providers {
    coder = {
      source  = "coder/coder"
      version = "~> 2.20"
    }
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "~> 3.6"
    }
  }
}

provider "coder" {}

# In-cluster configuration: coderd's ServiceAccount.
provider "kubernetes" {}

variable "namespace" {
  type        = string
  default     = "tax-assistant"
  description = "The claim's namespace the workspaces run in, where coderd's ServiceAccount may write OnyxWorkspace and nothing else."
}

variable "agent_namespace" {
  type        = string
  default     = "coder-agents"
  description = "The namespace of the agent token Secrets, which holds nothing else, and which the workspace's definition reads them from."
}

data "coder_workspace" "me" {}
data "coder_workspace_owner" "me" {}

data "coder_parameter" "home_size" {
  name         = "home_size"
  display_name = "Home volume (GiB)"
  description  = "The size of the volume mounted at /home/dev, which keeps the clone, the virtualenv, node_modules and the databases across stops. It may grow later, never shrink."
  type         = "number"
  default      = "50"
  mutable      = true
  validation {
    min       = 20
    max       = 200
    monotonic = "increasing"
  }
}

resource "coder_agent" "main" {
  os   = "linux"
  arch = "amd64"
  dir  = "/home/dev"

  # Git's identity is the owner's, in the agent's environment rather than in
  # the script, so no name reaches a shell. The rest is the developer's to
  # start (docs/coder.md, Starting Onyx).
  env = {
    GIT_AUTHOR_NAME     = coalesce(data.coder_workspace_owner.me.full_name, data.coder_workspace_owner.me.name)
    GIT_AUTHOR_EMAIL    = data.coder_workspace_owner.me.email
    GIT_COMMITTER_NAME  = coalesce(data.coder_workspace_owner.me.full_name, data.coder_workspace_owner.me.name)
    GIT_COMMITTER_EMAIL = data.coder_workspace_owner.me.email
  }

  startup_script = <<-EOT
    if [ ! -d "$HOME/onyx/.git" ]; then
      echo "~/onyx is not cloned yet: git clone --branch holos https://github.com/holos-run/onyx-foss.git ~/onyx"
    fi
  EOT

  display_apps {
    vscode                 = true
    web_terminal           = true
    ssh_helper             = true
    port_forwarding_helper = true
  }

  metadata {
    display_name = "CPU"
    key          = "cpu"
    script       = "coder stat cpu"
    interval     = 10
    timeout      = 1
  }
  metadata {
    display_name = "Memory"
    key          = "mem"
    script       = "coder stat mem"
    interval     = 10
    timeout      = 1
  }
  metadata {
    display_name = "Home"
    key          = "home"
    script       = "coder stat disk --path /home/dev"
    interval     = 60
    timeout      = 1
  }
}

# The build's agent token, in the agent token namespace, which the workspace's
# definition copies into the workspace's namespace for the pod to mount. The
# OnyxWorkspace names it and carries no token.
resource "kubernetes_secret_v1" "agent_token" {
  metadata {
    name      = "coder-${lower(data.coder_workspace.me.id)}-agent"
    namespace = var.agent_namespace
    labels = {
      "coder.com/workspace-id" = data.coder_workspace.me.id
    }
  }
  data = {
    token = coder_agent.main.token
  }
}

# The workspace. It lives as long as the Coder workspace: a stop sets running
# to false, which KRO answers by deleting the pod and keeping the volume, and
# a start sets it back with the new build's agent token. Deleting the Coder
# workspace deletes it, and KRO deletes its children with it.
resource "kubernetes_manifest" "workspace" {
  manifest = {
    apiVersion = "workspaces.holos.run/v1alpha1"
    kind       = "OnyxWorkspace"
    metadata = {
      name      = "coder-${lower(data.coder_workspace.me.id)}"
      namespace = var.namespace
      labels = {
        "coder.com/workspace-id"   = data.coder_workspace.me.id
        "coder.com/workspace-name" = data.coder_workspace.me.name
        "coder.com/owner"          = data.coder_workspace_owner.me.name
      }
    }
    spec = {
      owner   = data.coder_workspace_owner.me.name
      running = data.coder_workspace.me.start_count == 1
      storage = "${data.coder_parameter.home_size.value}Gi"
      # The build's short name, which names the pod: each build's agent token
      # is new, so a start after a stop makes a new pod. Ten hex digits of
      # the token's hash, which say nothing of the token.
      build = substr(sha256(coder_agent.main.token), 0, 10)
      agent = {
        tokenSecret = kubernetes_secret_v1.agent_token.metadata[0].name
        initScript  = coder_agent.main.init_script
      }
    }
  }

  # KRO stamps its own labels and a finalizer on the instance after the apply.
  computed_fields = ["metadata.labels", "metadata.annotations", "metadata.finalizers"]

  field_manager {
    name            = "coder"
    force_conflicts = true
  }

  # The token's Secret is written first, so KRO reads this build's token.
  depends_on = [kubernetes_secret_v1.agent_token]
}

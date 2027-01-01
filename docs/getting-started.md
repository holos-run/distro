---
weight: 10
---

# Getting started

Holos starts with a platform engineer. They install the platform broker once on
each cluster, say who may claim a project there, and offer capabilities, such as
static sites. Product engineers then claim projects and use what is offered, by
themselves or through their coding agent. So a platform team can answer the many
requests of product engineers without doing each one by hand.

This guide has two ways in. Take the one that fits you:

- **With an account in the Holos console.** Start with [The platform
  engineer](#the-platform-engineer). It goes from no cluster to a project that a
  product engineer claimed. The packages that it installs are commercial.
- **With no account.** Start with [Rung 1](#rung-1-look). The distro is open source.
  You can look at a render, and build a cluster on your own machine with a workload
  of yours on it.

[`AGENTS.md`](../AGENTS.md) says what each rung takes and what a laptop cluster does
to your machine. The [glossary](glossary.md) has the terms with a meaning of their own
here.

## The platform engineer

You do this part once for each cluster. The commands are in [Install and upgrade the
Holos packages](install-packages.md), and this part says in which order to run them.
It uses `tidepool-large`, a cluster on one Linux machine with 24 GB of memory.

You need an account in the Holos console, with the role Cluster Admin or Owner in an
organization. [Connect the cluster with the
broker](install-packages.md#7-connect-the-cluster-with-the-broker) says how to get one.

### 1. Make the cluster, with the packages

1. Prepare the machine, as [What it takes](#what-it-takes) says. Give it 24 GB of
   memory in place of 16.
2. [Fork and clone](#fork-and-clone) the distro.
3. Follow steps 2 to 6 of [Install and upgrade the Holos
   packages](install-packages.md#2-tell-cue-where-the-packages-are). At the end the
   cluster runs, and it offers static sites.

Where you have a cluster of the distro already, start with the third.

### 2. Install the broker, and set the claim policy

Follow [step 7](install-packages.md#7-connect-the-cluster-with-the-broker) of the same
guide, up to the broker's conditions. In it you:

- register the cluster in the console,
- write the claim policy, which says who may claim a project on the cluster and how many,
- install the broker, and enroll it with a token from the console.

The claim policy is in Git, so a change of it is a pull request. [Set the site's
values](platform-broker.md#3-set-the-sites-values) has each of its fields.

### 3. Offer a capability

A capability is something that a project can use. The files of the first step offer
`static-sites` to every project on the cluster. See it on the cluster:

```sh
kubectl -n holos-api get capabilities
```

The page of the cluster in the console lists it too, under **Capabilities**. Static
sites is free with your account. More capabilities, and ones that you design yourself,
need a subscription ([What is free](install-packages.md#what-is-free)).

You decide who has it, in Git. For example, let the owners of each project turn it on
themselves. In `holos/packages.cue`, add `enabledByDefault` beside `contact`:

```cue
		contact:          "the platform team"
		enabledByDefault: false
```

Then render, commit and push, as in step 6 of the install guide. This turns the
capability off for the projects that you have already, such as `sample`, until an owner
turns it on. [Limit them to some projects](static-sites.md#limit-them-to-some-projects)
has the other choices.

### 4. Give the product engineer a sign-in on the cluster

A person who claims a project needs a user in the cluster's Keycloak with the same email
address as in the console. Without one, the project still becomes **Ready**, but the
person cannot sign in to the cluster, and the project's page says under **Members** that
they have no account there. Add a file for each person, such as `holos/people/rosa.cue`:

```cue
package people

people: "rosa@example.com": {
	firstName: "Rosa"
	lastName:  "Diaz"
	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool-large"
}
```

Render, commit and push. Argo CD makes the user within a few minutes. The password is in
a Secret on the cluster, named for the local part of the address:

```sh
kubectl -n keycloak get secret seabank-user-rosa -o jsonpath='{.data.password}' | base64 -d; echo
```

## The product engineer

You need an account in the same organization of the console, and the sign-in on the
cluster that your platform team gave you. You install nothing on the cluster.

### 1. Claim a project

1. In the console, open **Projects** and choose **Claim a project**.
2. Give it an ID, and choose the billing account and the cluster.
3. Wait on the project's page until its state on the cluster is **Ready**. The broker has
   then made the project's namespace, with the same name, and you are its owner.

When the claim policy does not allow you, the page says so. Ask your platform team.

### 2. Turn on what you need

The project's page lists what the project can use, under **Capabilities**. Where a
capability says **Not enabled**, choose **Enable**. You need no pull request for it.

### 3. Use it

Connect your coding agent to the cluster. On the project's page, under **Clusters**, the
link **Connect agents to** your cluster opens the page with the command. The console lists
every cluster's connector under **Connectors** too. For Claude Code, on the machine that
runs the cluster:

```sh
claude mcp add --transport http holos https://holos-api.tidepool-large.localhost/mcp
```

Run Claude Code in the same folder, and run `/mcp` to sign in. Use the email address and
the password of the cluster, not your account of the console. Then ask for a page to be
published in your project. [Check that they
work](static-sites.md#check-that-they-work) says how to see it.

When you no longer need the project, release it on its page. [What a release
does](platform-broker.md#what-a-release-does) says what happens then.

## Rung 1: look

Clone, render, and read the manifests. There is no cluster on this rung, and
nothing is installed outside the clone.

The platform is CUE in `holos/`. A render turns it into plain Kubernetes
manifests in `holos/deploy/`, one file per resource, which are committed
beside the CUE and are what Argo CD syncs to a cluster. So a render of an
unchanged clone reproduces what is committed, and a render after an edit
shows, as a diff, everything the edit changes on every cluster.

You need git, curl, tar, gzip, bash, and sha256sum or shasum, on Linux
(x86_64 or arm64) or macOS (arm64), and about 500 MB of disk.

### Render

```sh
git clone https://github.com/holos-run/distro.git
cd distro/holos
./tools.sh
./render.sh
git status
```

`tools.sh` downloads the four tools a render runs, holos, cue, helm and
kubectl, at the versions the committed manifests were rendered with, checks
each against its SHA-256, and puts them in `.tools/bin` at the top of the
clone. The Substrate files one component renders from are committed in
`holos/vendor/substrate/<commit>/`, so there is nothing else to fetch. It takes under a minute
and can be run again at any time; it downloads only what is missing.

`render.sh` checks those tools first, and stops there,
having changed nothing, if one is missing or at another version. Then it
runs `cue vet` of every package and `holos render platform`. The render itself removes
a file the CUE no longer renders: `deploy/holos.manifest.json` lists what it
wrote last. On a 16-core Linux machine, on 2026-12-05, the vet took 26
seconds, the render 25, and `render.sh` 53 in all. On a fresh Debian 13 VM
with 8 vCPUs and 16 GiB, on 2026-11-30, before the platform moved to holos
v0.107.0, `tools.sh` and `render.sh` together took 43 seconds. Plan for about
a minute.

`git status` then prints nothing to commit. That is the result: the
manifests in git are exactly what the CUE renders, and CI holds every pull
request to it.

What was rendered is in `deploy/clusters/<cluster>/components/<component>/`.
`tidepool` is a newcomer's laptop cluster, Talos in Docker,
and `estuary` is an example that nobody runs; `clusters.cue` describes them. A good first
read is one small component and the CUE it came from:

```sh
ls deploy/clusters/estuary/components/
ls deploy/clusters/estuary/components/cert-manager/
less components/cert-manager/cert-manager.cue
```

### Change the brand

Every name the distribution chooses for itself, its controllers'
namespaces, its Keycloak client and users, the titles a person reads, is
built from one value, `Brand` in `brand.cue`. An unchanged clone renders
Bank of the Salish Sea, with the slug `seabank`. Set your own in a file
beside it, as `brand.cue` describes, and render:

```sh
cat > my-brand.cue <<'EOF'
package holos

Brand: {name: "Example Bank", slug: "example-bank"}
EOF
./render.sh
git status --short -uall | less
```

Every file whose name held `seabank` is listed as deleted, and the same
file appears as new with `example-bank` in its place: the
`seabank-controller` and `seabank-authenticator` components' directories,
their Argo CD Applications, the management namespaces, the controller's
Keycloak and Quay credentials. About half as many are modified where
they stand, because they refer to one of those names. One of them shows both
fields at work:

```sh
git diff deploy/clusters/estuary/components/keycloak-realm/keycloakrealmimport-default.yaml
```

The realm's `displayName` goes from Bank of the Salish Sea to Example Bank,
and the client named `seabank-controller`, its service user and the Secrets they
read take the new slug. Nothing of the old name is left in the render:

```sh
grep -r seabank deploy | wc -l    # 0
```

Put the clone back as it was:

```sh
rm my-brand.cue
git restore deploy
git clean -fdq deploy
git status                        # nothing to commit
```

### Add a claim

A tenant gets its place on a cluster through a claim, one small file in
`projects/` that names the project, the clusters it lands on and its owners.
Write one and render:

```sh
cat > projects/my-project.cue <<'EOF'
package projects

projects: "my-project": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "estuary"
	owners: "lena@example.internal": _
}
EOF
./render.sh
git status --short
```

The claim selects `estuary`. New there:

- `deploy/clusters/estuary/components/project-my-project/`, what the
  platform makes for the project: its namespace, the owners' RoleBinding,
  its Keycloak groups and the owner's user, its Quay organization, its Argo
  CD AppProject and Application, its wildcard certificate and listener, and
  its Substrate atespace;
- `components/argocd-apps/application-project-my-project.yaml`, the
  Application that syncs that directory;
- `deploy/clusters/estuary/projects/my-project/`, the directory the
  project's own Application syncs.

Every claim's Application shares a sync wave, so no other Application moves.

```sh
ls deploy/clusters/estuary/components/project-my-project/
git diff
```

Put the clone back:

```sh
rm projects/my-project.cue
git restore deploy
git clean -fdq deploy
git status                        # nothing to commit
```

`holos/README.md` is the reference for everything rendered here, and the
runbook of the garage's clusters: Projects for a claim's fields, and
`brand.cue` itself for what the brand does and does not name.

## Rung 2: tidepool on your machine

Rung 2 is a Holos cluster of your own, `tidepool`, with a workload of yours
deployed on it behind sign-in. tidepool is Talos in Docker on one Linux
machine: a control plane and a worker, each a container, beside a plain
registry for your images. Its names are `<service>.tidepool.localhost`, which
answer on your machine's loopback alone.

Argo CD on tidepool syncs from GitHub, not from your working tree, so a
workload of your own has to be in a fork of the distro on GitHub that Argo CD
can read. That is the only reason to fork: a clone of holos-run/distro on
`main` brings tidepool up from the committed render with no fork and no push.
This guide forks, because its goal is your own workload.

### What it takes

- A Linux machine with 16 GB of memory and 6 CPUs. Not macOS and not Docker
  Desktop: the cluster is privileged containers on the host's kernel.
- A kernel that runs Talos v1.14 as a container: 6.15 or later, 6.14.2 or
  later, or 6.13.11 or later. Debian 13 runs tidepool on its trixie-backports
  kernel, not on the 6.12 kernel it ships with, once the install block below
  puts it in and the machine reboots.
- Rootful Docker Engine 28 or later, with cgroup v2 and buildx, which your
  user can reach.
- git, Go (any version that fetches a newer toolchain itself, as Debian 13's
  does), and `certutil` for the browser's trust.
- Ports 443, 80 and 5001 free on the loopback, and tidepool's subnet free:
  `subnet` in
  [`providers/talos/clusters/tidepool/talosvm.json`](../providers/talos/clusters/tidepool/talosvm.json)
  names it.
- A GitHub account, and a way to push to your fork from this machine: an SSH
  key or a token.

On Debian 13, which the times below were measured on, this installs all of
it. Every line with sudo changes your machine and is yours to run, or your
agent's only once you have said yes. The reboot after it is yours alone. On another distribution install the same
with its own packages, and Docker Engine as
<https://docs.docker.com/engine/install/> says.

```sh
sudo apt-get update
sudo apt-get install -y ca-certificates curl
# Debian's backports, which carry the newer kernel, if apt does not list them yet.
grep -rqs trixie-backports /etc/apt/sources.list /etc/apt/sources.list.d/ ||
  echo 'deb http://deb.debian.org/debian trixie-backports main' | sudo tee /etc/apt/sources.list.d/trixie-backports.list
# Docker's own apt repository and its signing key: Debian's docker.io is older than 28.
sudo install -m 0755 -d /etc/apt/keyrings
sudo curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc
echo "deb [signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian trixie stable" |
  sudo tee /etc/apt/sources.list.d/docker.list
sudo apt-get update
# The backports kernel, which runs Talos v1.14; it takes effect at the reboot.
sudo apt-get install -y -t trixie-backports "linux-image-$(dpkg --print-architecture)"
sudo apt-get install -y git golang-go libnss3-tools \
  docker-ce docker-ce-cli containerd.io docker-buildx-plugin
# The docker group lets your user reach Docker's socket, which is as good as
# root on this machine; it takes effect at your next login.
sudo usermod -aG docker "$USER"
```

Then reboot, into the new kernel and your new group. The reboot ends every
session on the machine, an agent's too. If an agent does this guide for you,
it does not run or schedule the reboot: it gives it to you, and tells you what
to say when the machine is back, such as "the machine is back from the
reboot; continue docs/getting-started.md at the `uname -r` and `docker info`
check". A new session with no memory of the old one can continue from that.

```sh
sudo reboot
```

After the reboot, `uname -r` names the backports kernel and `docker info`
answers without sudo.

### Fork and clone

Fork holos-run/distro on GitHub, as a public repository, with its `main`:
<https://github.com/holos-run/distro/fork>. Then clone your fork, `<you>`
being your GitHub user, and set who your commits are by if git does not know
yet:

```sh
git clone https://github.com/<you>/distro.git
cd distro
git config user.name >/dev/null || git config --global user.name "Your Name"
git config user.email >/dev/null || git config --global user.email "you@example.com"
```

If you push over SSH, clone `git@github.com:<you>/distro.git` instead; Argo CD
still reads the fork anonymously over HTTPS. If rung 1's clone is in
`distro` already, clone into another directory, or point that one at your
fork with `git remote set-url origin` and the URL above.

A public fork publishes everything committed to it. If you will run clusters
at a site of your own, past tidepool, keep the site's addresses, domains and
owners out of the fork, in a site directory: [A site of your own](sites.md).

### One command

From the clone's root:

```sh
holos/tools.sh
holos/tools.sh talosctl
./tidepool.sh up
```

The two `tools.sh` lines install the render's tools and the `talosctl` of
tidepool's Talos into `.tools/bin` in the clone. `tidepool.sh up` checks Go,
then Docker and its kernel before it downloads anything more, then the tools;
it builds the programs it runs, then checks memory, CPUs, ports and subnet
before it makes anything. Each check says what is missing. It uses no sudo,
and writes only the clone, Go's caches, the Substrate fork's source it
builds `ate-setup` and `kubectl ate` from (`holos/substrate/` in the user's
cache directory: `$XDG_CACHE_HOME`, else `~/.cache`, on Linux), Docker, and its state directory, `~/.config/holos/talos/tidepool`.

The first run takes two and a half to three minutes, most of it Go fetching its
toolchain and building the programs `up` runs. With 6 CPUs it took a little more than four.
It writes `holos/fork.cue`,
which points tidepool at your fork's branch, renders, and stops with exit
status 2, printing a `git add`, a `git commit` and a `git push`. Run them: the
render Argo CD syncs is the one in your fork. Then run it again, and leave
the clone's files alone until it ends (see below):

```sh
./tidepool.sh up
```

This one builds the cluster and waits until every Argo CD Application is
`Synced` and `Healthy`, saying each minute what it waits on. It took 22 to 36
minutes in seven runs on a fast connection, so plan for 22 to 40, and
downloaded about 3.4 GB, most of it images: about 25 to 45 minutes and 3.9 GB
in all from the clone. It ends by printing:

- three `export` lines, `PATH` with the clone's tools, and the cluster's
  `KUBECONFIG` and `TALOSCONFIG`, for the shell you use with tidepool;
- the trust step, a `talosvm root` command;
- the URLs of the start page (`start`), Argo CD, Keycloak and `hello`, a
  sample page;
- the sample admin to sign in as, `admin` (`admin@example.com`), and the
  command that prints its password.

Run the three `export` lines in the shell you keep for tidepool; the steps
below use its `kubectl`.

If it stops, read what it says, fix that, and run it again: every step checks
whether it is done first, so a second run resumes where the first stopped.

Every `up` renders the working tree near its start, at
`==> 5/11 the fork Argo CD syncs` (`cmd/tidepool/fork.go`), and every later
`up` renders it again. So write the files of your own claim (Your own
workload, below) only after `up` has finished. If your claim's files are in
the tree when `up` renders, it prints
`tidepool: the render changed:`
and the paths under `holos/deploy`, and stops with exit status 2; if the
render refuses the claim, `up` exits 1 after `render.sh`'s error. Do not
commit only what it prints, which leaves your claim's own files out of the
commit. Either finish the claim and commit and push it whole, as step 5 of
Your own workload does, or move your files out of `holos/`; then run `up`
again, which renders again and puts `holos/deploy` back.

### Trust the cluster's root

tidepool mints its own certificate authority, which your browser does not
trust yet. Run the `talosvm root` command the ending printed. It changes
nothing: it writes the root to `~/.config/holos/talos/tidepool/root-ca.pem`
and prints its subject, its SHA-256 fingerprint and the names it may sign,
DNS names under `tidepool.localhost`, `svc` and `svc.cluster.local`, and no IP
address. That constraint is why trusting it on your own machine is
reasonable: it can vouch for the cluster's own names and nothing else. Then
it prints commands, with what each is for:

- for your system's store, which curl and `kubectl` read, on Debian and
  Ubuntu or on Fedora, with sudo;
- for the browsers' own stores, `~/.pki/nssdb` for Chromium and Chrome, and
  each Firefox profile, without sudo;
- one line for `/etc/hosts`, by the commands it prints, with sudo, for the
  platform's names that `kubectl` and other Go programs look up;
- and the commands that undo all of it.

Run the ones for your system and your browsers, and the ones that write the
`/etc/hosts` line.
Restart the browser. Then:

```sh
curl https://hello.tidepool.localhost/
```

answers with a page, with no certificate error.

### Sign in as the sample admin

Run the password command the ending printed, and open
<https://argocd.tidepool.localhost/> on this machine. Choose Log in via
Keycloak, and sign in as `admin` with that password. Every Application is
there, `Synced` and `Healthy`.

The sample claim's route, <https://web.sample.tidepool.localhost/>, answers
behind the same sign-in. It is Traefik's whoami, which shows the request it
received, with the headers that say who signed in:
`X-Forwarded-Preferred-Username: admin` among them. Now sign out: type or
paste this into the browser's address bar,

```text
https://web.sample.tidepool.localhost/oauth2/sign_out
```

That ends your Keycloak session, not just this page's, and the browser lands
on Keycloak's sign-in form: the next sign-in, below, is as someone else. Do
not follow it as a link from another site, this guide on GitHub included: the
route sends such a request to the page itself without signing you out, so no
other site can sign you out. Still signed in as `admin`, you would get a 403
from your own workload in step 7.

### Your own workload

Start this section once the second `up` has printed its ending: `up` renders
the working tree, and a claim half written when it does stops it (One
command, above).

A workload on tidepool is a claim: a small CUE file in `holos/projects/` that
names the project, the clusters it lands on, its owners and its route, and a
directory beside it of plain Kubernetes manifests. Its owner is a person in
`holos/people/`. Here the person is Rosa, `rosa@example.com`, and the claim is
`rosa-app`. Use your own name and email, and a claim name of your own, in
every step.

Your username comes from your email: its local part, lower-cased, with each
run of anything but `a-z` and `0-9` turned to a dash and any dash at either
end dropped, so `rosa@example.com` is `rosa` and `Rosa.Diaz@example.com` is
`rosa-diaz`. You sign in with it, and your password is in the Secret
`seabank-user-<username>`, which step 7 reads.

Name the claim for what it holds, not for yourself: a claim may not take a
person's username, so `rosa` is refused, by `cue vet`, with a sentence that
says so. A claim's name is lower-case letters, digits and single dashes.

Run these from the clone's root, in the shell where you ran the three
`export` lines the ending printed; step 1 starts with `cd holos`, and the rest
run there.

**1. Add yourself as a person.** Your name goes in Keycloak, so your first
sign-in asks for nothing; your password is generated in the cluster.

```sh
cd holos
cat > people/rosa.cue <<'EOF'
package people

people: "rosa@example.com": {
	firstName: "Rosa"
	lastName:  "Diaz"
}
EOF
```

**2. Write the claim.** It lands on tidepool, makes you its owner, and routes
`https://web.rosa-app.tidepool.localhost` to its `Service` `rosa-app` on port
80, behind sign-in:

```sh
cat > projects/rosa-app.cue <<'EOF'
package projects

projects: "rosa-app": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
	owners: "rosa@example.com": _
	route: {
		host:    "web"
		service: "rosa-app"
		port:    80
	}
}
EOF
```

**3. Push your image** to the plain registry beside tidepool, as
`localhost:5001/<claim>/<image>`. If you have none, this one serves a page on
port 8080, with a link that signs out:

```sh
mkdir -p ~/rosa-app
cat > ~/rosa-app/Dockerfile <<'EOF'
FROM nginxinc/nginx-unprivileged:1.29-alpine
USER root
RUN printf '%s\n' '<h1>Hello from rosa-app</h1>' '<p><a href="/oauth2/sign_out">Sign out</a></p>' \
      > /usr/share/nginx/html/index.html && \
    printf '%s\n' 'server {' '  listen 8080;' '  root /usr/share/nginx/html;' \
      '  add_header Cache-Control no-store;' '}' > /etc/nginx/conf.d/default.conf
USER 101
EXPOSE 8080
EOF
docker build -t localhost:5001/rosa-app/web:v1 ~/rosa-app
docker push localhost:5001/rosa-app/web:v1
```

It runs as the unprivileged user 101, and its pages say
`Cache-Control: no-store`. A page behind sign-in that the
browser may cache is shown again from the cache after you sign out, as if
you had not.

The cluster runs the image by its digest,
`localhost:5001/rosa-app/web@sha256:...`, which step 4 reads with `docker
inspect`. The registry has no authentication, so anything on this machine
could push a new image under the tag `v1`; a digest names exactly the image
you pushed.

**4. Copy the sample's manifests** into the claim's directory, rename them,
and give them your image by digest and the port it listens on:

```sh
cp -r projects/sample projects/rosa-app
sed -i 's/: sample$/: rosa-app/' projects/rosa-app/*.yaml
image=$(docker inspect --format '{{index .RepoDigests 0}}' localhost:5001/rosa-app/web:v1)
sed -i -e "s|^\( *image: \).*|\1$image|" -e 's|containerPort: 80$|containerPort: 8080|' projects/rosa-app/deployment.yaml
git diff --no-index projects/sample projects/rosa-app || true   # exits 1 when they differ, as here
```

The first `sed` renames the `Deployment`, the `Service` and their label, the
lines that end in `: sample`; the comments still describe the sample. The
diff shows those, the image and the port. The `Service` keeps port 80, which
reaches the container's port by its name, `http`, so the route's `port: 80`
holds. A claim's manifests may be `Deployment`, `StatefulSet`, `Job`,
`CronJob`, `Service`, `ConfigMap`, `ServiceAccount`, `PersistentVolumeClaim`,
`HorizontalPodAutoscaler` and `NetworkPolicy`, in the claim's namespace; the render refuses anything else
with the file in the message.

**5. Render, commit and push.**

```sh
./render.sh
git status --short
git add people/rosa.cue projects/rosa-app.cue projects/rosa-app deploy
git commit -m "Add the claim rosa-app, with Rosa as its owner"
git push
```

`git status` lists, under `deploy/clusters/tidepool/`, the new
`components/project-rosa-app/`, the claim's namespace, roles, Keycloak
groups, client and sign-in proxy among them; `projects/rosa-app/`, your
manifests; its Application in `components/argocd-apps/`; your password's
generator in `components/keycloak-realm/`; and changes to the authenticator's
allowlist. No other cluster changes.

**6. Watch it sync.** Argo CD sees the push and syncs the claim in two to
three minutes, into two Applications: `project-rosa-app`, the platform's
part, then `rosa-app`, your manifests. To watch them, as a person, press
Ctrl-C once both are `Synced` and `Healthy`:

```sh
kubectl -n argocd get applications -w | grep -E '^NAME|rosa-app'
```

Or wait for them, as an agent would, with commands that end: the first two
until each exists, the third until both are `Healthy`. Each wait for an
Application to exist names only that one: with two names, `--for=create`
(kubectl v1.37) fails at once with `NotFound` instead of waiting. By the
third, both exist, so it can name both.

```sh
kubectl -n argocd wait application/project-rosa-app --for=create --timeout=10m
kubectl -n argocd wait application/rosa-app --for=create --timeout=10m
kubectl -n argocd wait application/project-rosa-app application/rosa-app --for=jsonpath='{.status.health.status}'=Healthy --timeout=10m
kubectl -n rosa-app get deployment,service
```

**7. Sign in as yourself.** Read your password:

```sh
PATH="$(git rev-parse --show-toplevel)/.tools/bin:$PATH" kubectl --kubeconfig ~/.config/holos/talos/tidepool/kubeconfig -n keycloak get secret seabank-user-rosa -o jsonpath='{.data.password}' | base64 -d; echo
```

Open <https://web.rosa-app.tidepool.localhost/>, sign in at Keycloak as your
username, `rosa` here, with it, and your page answers. For another username,
the Secret is `seabank-user-<username>`. Only the claim's owners, editors and
viewers get through: signed in as `admin`, who is none of them, the same URL
is a 403.

**8. Sign out** with the page's own link, or type or paste this into the
address bar:

```text
https://web.rosa-app.tidepool.localhost/oauth2/sign_out
```

Either ends your Keycloak session, and the browser lands on Keycloak's
sign-in form. A link to it from another site only redirects to the page,
still signed in.

From here, `holos/README.md` is the reference: Adding a project for each
field of a claim and what its render holds, A claim's own manifests for what a
claim may sync, A claim's route for how sign-in works, Adding a person, and
Logging in with kubectl for `kubectl` as yourself through Keycloak.

**Temporal.** On a cluster that runs Temporal for claims, such as `estuary`, a
claim opts in with `temporal: true`, and its owners and editors run workers for its
workflows. tidepool does not take Temporal. [`temporal.md`](temporal.md) is
the guide, from opting in to a worker and what to check when a call is
refused.

## Living with it

**Restart.** tidepool's containers have no restart policy, so after your
machine reboots, or Docker restarts, the cluster is stopped. Bring the same
cluster back, with the same root, passwords and workloads, from the clone's
root; it took about 6 minutes:

```sh
./tidepool.sh up
```

**Tear down.** This removes the cluster's containers, volumes and network,
the plain registry and its images, the kubeconfig contexts and cached logins,
and the state directory, `~/.config/holos/talos/tidepool`. It took about a
minute. It changes nothing that takes sudo, and prints the commands for that
instead: those that stop your machine trusting the cluster's root, the `sed`
that removes the `/etc/hosts` line, and those that put back the kernel
parameters the cluster changed, which a reboot also puts back.

```sh
./tidepool.sh down
```

**Start over.** `./tidepool.sh up` after a tear down builds a new cluster,
in about the time of the second run above, with a new root. Your fork, its
claim and `holos/fork.cue` are untouched, and the new cluster syncs them.

The plain registry went with the tear down, and with it your image, so
`rosa-app` cannot start, and `up`'s wait for every Application `Synced` and
`Healthy` would not end before its two-hour timeout. Push the image again
while `up` waits, once it has printed the step after the registry's, a line
that begins

```text
==> 8/11 Talos
```

from another shell, in the clone. Docker kept the image, and the push puts
the same image, with the same digest, in the new registry:

```sh
docker push localhost:5001/rosa-app/web:v1
```

While your machine still trusts the old root, the ending prints the
`talosvm untrust` command that removes it in place of the trust step. Run it,
and the commands it prints, then run `./tidepool.sh up` again: it finds the
cluster up, and its ending prints the trust step.

**A larger one.** tidepool has no room for the [packages](packages.md), such as the Holos
API. `tidepool-large` does, on a machine with 24 GB of memory. Use it in place of
tidepool: tear tidepool down first, and give each command its name, such as
`./tidepool.sh up -cluster tidepool-large`. The names on it are
`<service>.tidepool-large.localhost`. [On a laptop](packages.md#on-a-laptop) says more.

## The limits

- **Linux only.** A render runs on macOS too, but the cluster does not: the
  Docker provider refuses Docker Desktop, whose containers run in a VM of its
  own, and rootless Docker.
- **A cluster on another machine.** `.localhost` is the machine the browser
  runs on, so a tidepool on a VM or a box under the desk is reached through
  an SSH forward of its port 443 to this machine's 443, with its root copied
  here and trusted here, and the `/etc/hosts` lines written here:

  ```sh
  # On the remote machine, from the clone's root.
  PATH="$PWD/.tools/bin:$PATH" talosvm root -cluster tidepool -out /tmp/tidepool-root-ca.pem
  # Here. Linux lets only root bind 443, hence sudo, with your own key; macOS
  # lets anyone bind a port below 1024 on loopback.
  scp user@remote:/tmp/tidepool-root-ca.pem ~/tidepool-root-ca.pem
  sudo ssh -i ~/.ssh/id_ed25519 -N -L 127.0.0.1:443:127.0.0.1:443 user@remote
  ```

  Then run the commands `root` printed, with `~/tidepool-root-ca.pem` in
  place of its path. Forward 443 itself, not a port of your choosing:
  Keycloak sends the browser to `https://keycloak.tidepool.localhost/...`,
  with no port, during every sign-in.
- **Browsers in a snap or a Flatpak.** The trust commands reach `~/.pki/nssdb`
  and every Firefox profile there is when they run, a snap's or a Flatpak's
  Firefox included, so start Firefox once before them. A Chromium installed
  as a snap or a Flatpak keeps its store elsewhere, which they do not reach:
  the comment beneath them says where, for the `certutil -A` line with that
  `-d`.
- **`.localhost` in a pod.** In the cluster every name under
  `tidepool.localhost` resolves to the ingress gateway, so the platform's own
  services reach each other by the names the browser uses. But curl treats
  `.localhost` as its own loopback and never asks, so
  `curl https://hello.tidepool.localhost` in a pod is refused. A Go or Java
  client is not, nor curl with `--resolve`.
- **The plain registry.** `localhost:5001` is plain HTTP with no
  authentication, on this machine's loopback. Anything that reaches it can
  push a new image under a tag the cluster runs, which is why a claim deploys
  by digest, and why no shared cluster takes it.
- **Your claim's quota.** On tidepool a claim's namespace may request 1 CPU
  and 256 MiB of memory in all, limit its pods to 1 GiB, and run 10 pods,
  and a container that states no resources gets 10m, 32 MiB and a 256 MiB
  limit. It may also ask for 10 GiB of storage, and have one database cluster, two
  buckets and two workloads. The quota is a little larger than this, and keeps the rest for one
  restore of a database. A pod past that is refused with a message that names
  `platform-quota-ask-site-owners`; a claim asks for more, up to the
  cluster's cap, with `quota` in its file (`holos/README.md`, A claim's
  quota).
- **What sign-in keeps out.** A claim's route lets in its owners, editors and
  viewers, and keeps out everyone else, the platform's own admin among them.
  It does not keep out the claim's owners or editors from the rest of the
  claim: an owner administers the namespace and an editor writes its
  workloads, so either could replace or remove the sign-in proxy, and a
  viewer's trust in the route is trust in the owners and editors.

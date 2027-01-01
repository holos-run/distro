// Package rustfs is the Job that registers buckets with a RustFS: the two
// stores of the platform, rustfs and data-store (components/rustfs,
// components/data-store), each render one. It is a package of its own, which only
// they import, so that no other component evaluates it.
package rustfs

import (
	"list"
	"strings"
)

// #Register is the Job and the ConfigMap of its script, in resources. For each
// bucket it makes the bucket, a user and a policy that opens that bucket alone.
#Register: {
	// name is both objects', in namespace.
	name:      string
	namespace: string
	// endpoint is the store's, and root the Secret with its root user, under the
	// keys RootKeys.
	endpoint: string
	root:     string
	// image is that of rc, RustFS's own client. Its admin commands speak
	// RustFS's IAM API; MinIO's mc admin does not.
	image: string
	// consumers are the buckets, one for each consumer. The keys access-key and
	// secret-key of the consumer's user are in the Secret prefix and the bucket's
	// name.
	consumers: [...string]
	prefix: string
	// readGrants are, for a bucket, the consumers whose users may list and read
	// it too, and not write it.
	readGrants: [string]: [...string]
	// listers are, for a bucket, users that may list it, and neither read nor
	// write an object, such as a program that tells how much room something
	// takes. A lister has no bucket of its own, and its keys are in a Secret as a
	// consumer's are.
	listers: [string]: [...string]

	let Name = name
	let Namespace = namespace
	let Endpoint = endpoint
	let Root = root
	let Image = image
	let Consumers = consumers
	let Prefix = prefix
	let ReadGrants = readGrants
	let Listers = listers

	resources: {
		// The Job's script, mounted rather than inlined, so a change to it
		// is a diff of a file and the Job's command stays short.
		ConfigMap: (Name): {
			metadata: namespace: Namespace
			data: "register.sh": RegisterScript
		}

		// The Job registers the consumers with RustFS: their
		// buckets, a user per consumer with the keys in its Secret, and a
		// policy limiting that user to its bucket. Every step converges, so
		// it runs on every sync: an Argo CD PostSync hook, after RustFS is
		// Healthy, deleted and re-created each time (BeforeHookCreation),
		// since a Job's template cannot change in place. A rebuilt
		// cluster, whose Secrets are new, ends up with users that match.
		//
		// It is deleted as soon as it succeeds (HookSucceeded), its pod with
		// it. The kubelet does not watch an immutable Secret: it keeps the
		// copy it has for as long as any pod on the node names the Secret,
		// and hands that copy to every new pod there. A completed pod left
		// behind would hand a rotated key's old value to the next run on
		// its node. A failed Job stays until the next sync, for its logs.
		Job: (Name): {
			metadata: {
				namespace: Namespace
				annotations: {
					"argocd.argoproj.io/hook":               "PostSync"
					"argocd.argoproj.io/hook-delete-policy": "BeforeHookCreation,HookSucceeded"
				}
			}
			spec: {
				backoffLimit: 6
				// The script waits five minutes at most for RustFS; the
				// rest is a few seconds of requests.
				activeDeadlineSeconds: 600
				template: spec: {
					restartPolicy:                "OnFailure"
					automountServiceAccountToken: false
					securityContext: {
						runAsNonRoot: true
						runAsUser:    10001
						runAsGroup:   10001
						seccompProfile: type: "RuntimeDefault"
					}
					containers: [{
						"name":  "register"
						"image": Image
						command: ["/bin/sh", "/scripts/register.sh"]
						env: [
							for K in RootKeys {
								name: K
								valueFrom: secretKeyRef: {name: Root, key: K}
							},
							// rc reads an alias from RC_HOST_<alias>. The
							// generated keys are letters and digits, so
							// they need no escaping in the URL.
							{
								name:  "RC_HOST_rustfs"
								value: strings.Replace(Endpoint, "://", "://$(RUSTFS_ACCESS_KEY):$(RUSTFS_SECRET_KEY)@", 1)
							},
							{name: "RC_CONFIG_DIR", value: "/tmp/rc"},
							for C in list.Concat([Consumers, [for _, L in Listers for U in L {U}]]) for K in ["access-key", "secret-key"] {
								name: (#Env & {consumer: C, key: K}).out
								valueFrom: secretKeyRef: {name: "\(Prefix)\(C)", key: K}
							},
						]
						volumeMounts: [
							{name: "scripts", mountPath: "/scripts"},
							{name: "tmp", mountPath: "/tmp"},
						]
						resources: {
							requests: {cpu: "10m", memory: "32Mi"}
							limits: memory: "128Mi"
						}
						securityContext: {
							allowPrivilegeEscalation: false
							readOnlyRootFilesystem:   true
							capabilities: drop: ["ALL"]
						}
					}]
					volumes: [
						{name: "scripts", configMap: name: Name},
						{name: "tmp", emptyDir: {}},
					]
				}
			}
		}
	}

	// RegisterScript is the Job's script. For each consumer it creates the
	// bucket, writes the policy, adds the user (which resets the secret key of a
	// user that exists), attaches the policy, and removes any other user holding
	// that policy: the user of a rotated key, whose access key, its name, has
	// changed. Then, for each bucket in ReadGrants, it writes the read policy
	// <bucket>-read, attaches it to the group <bucket>-readers, and makes the
	// readers' users the group's members and no others. A read grant goes on a
	// group, not on the user: rc's attach replaces a user's policies with the
	// ones it names, so the consumer's own registration would drop it. A rotated
	// key's user leaves the group when register removes it. Last, each bucket in
	// Listers gets the policy <bucket>-list, which its listers' users hold and no
	// other user. Its consumers come from the environment the Job sets.
	let RegisterScript = """
		#!/bin/sh
		# Registers each consumer's bucket, user and policy with RustFS. Every
		# step converges, so it is safe to run again.
		set -euo pipefail

		# Wait for the S3 API; on a cold start the Job can run first.
		i=0
		until rc ready rustfs >/dev/null 2>&1; do
		  i=$((i + 1))
		  [ "$i" -lt 60 ] || { echo "rustfs is not ready"; exit 1; }
		  sleep 5
		done

		register() {
		  bucket=$1 access_key=$2 secret_key=$3
		  rc mb --ignore-existing "rustfs/$bucket"
		  cat >"/tmp/$bucket.json" <<EOF
		{
		  "Version": "2012-10-17",
		  "Statement": [{
		    "Effect": "Allow",
		    "Action": [
		      "s3:ListBucket", "s3:GetBucketLocation", "s3:ListBucketMultipartUploads",
		      "s3:GetObject", "s3:PutObject", "s3:DeleteObject",
		      "s3:ListMultipartUploadParts", "s3:AbortMultipartUpload"
		    ],
		    "Resource": ["arn:aws:s3:::$bucket", "arn:aws:s3:::$bucket/*"]
		  }]
		}
		EOF
		  rc admin policy create rustfs "$bucket" "/tmp/$bucket.json"
		  rc admin user add rustfs "$access_key" "$secret_key"
		  rc admin policy attach rustfs "$bucket" --user "$access_key"
		  # Any other user with this policy has a key that was rotated away.
		  # Under pipefail, a failed listing fails the Job.
		  holders=$(rc admin policy entities rustfs --policy "$bucket" --json |
		    jq -er --arg p "$bucket" '.data.policy_mappings[] | select(.policy == $p) | .users[]')
		  for user in $holders; do
		    [ "$user" = "$access_key" ] || rc admin user remove rustfs "$user"
		  done
		  echo "registered $bucket"
		}

		\(strings.Join([for C in Consumers {
		let AK = (#Env & {consumer: C, key: "access-key"}).out
		let SK = (#Env & {consumer: C, key: "secret-key"}).out
		"register \(C) \"$\(AK)\" \"$\(SK)\""
	}], "\n"))
		\(GrantScript)\(ListScript)
		"""

	// GrantScript is the part of RegisterScript that grants ReadGrants, empty on
	// a cluster with none.
	let GrantScript = {
		if len(ReadGrants) == 0 {out: ""}
		if len(ReadGrants) > 0 {out: """

			# grant_read lets the users whose access keys follow bucket $1 list and
			# read it, and not write it, through group $1-readers and its policy
			# $1-read, and removes every other member from the group.
			grant_read() {
			  bucket=$1
			  shift
			  cat >"/tmp/$bucket-read.json" <<EOF
			{
			  "Version": "2012-10-17",
			  "Statement": [{
			    "Effect": "Allow",
			    "Action": ["s3:ListBucket", "s3:GetBucketLocation", "s3:GetObject"],
			    "Resource": ["arn:aws:s3:::$bucket", "arn:aws:s3:::$bucket/*"]
			  }]
			}
			EOF
			  rc admin policy create rustfs "$bucket-read" "/tmp/$bucket-read.json"
			  members=$(echo "$@" | tr ' ' ',')
			  rc admin group add rustfs "$bucket-readers" --members "$members"
			  rc admin policy attach rustfs "$bucket-read" --group "$bucket-readers"
			  current=$(rc admin group info rustfs "$bucket-readers" --json | jq -er '.members[]')
			  for user in $current; do
			    case " $* " in
			      *" $user "*) ;;
			      *) rc admin group rm-members rustfs "$bucket-readers" "$user" ;;
			    esac
			  done
			  echo "granted read on $bucket"
			}

			\(strings.Join([for B, READERS in ReadGrants {
			strings.Join(list.Concat([["grant_read \(B)"], [for R in READERS {"\"$\((#Env & {consumer: R, key: "access-key"}).out)\""}]]), " ")
		}], "\n"))

			"""
		}
	}.out

	// ListScript is the part of RegisterScript that makes Listers, empty on a
	// cluster with none.
	let ListScript = {
		if len(Listers) == 0 {out: ""}
		if len(Listers) > 0 {out: """

				# allow_list makes the policy $1-list, which lists bucket $1 and neither
				# reads nor writes an object.
				allow_list() {
				  bucket=$1
				  cat >"/tmp/$bucket-list.json" <<EOF
				{
				  "Version": "2012-10-17",
				  "Statement": [{
				    "Effect": "Allow",
				    "Action": ["s3:ListBucket"],
				    "Resource": ["arn:aws:s3:::$bucket"]
				  }]
				}
				EOF
				  rc admin policy create rustfs "$bucket-list" "/tmp/$bucket-list.json"
				}

				# add_lister gives the user $2 the policy $1-list and no other.
				add_lister() {
				  bucket=$1 access_key=$2 secret_key=$3
				  rc admin user add rustfs "$access_key" "$secret_key"
				  rc admin policy attach rustfs "$bucket-list" --user "$access_key"
				  echo "added a lister of $bucket"
				}

				# drop_listers removes each other user that holds the policy $1-list: one
				# whose key was rotated away.
				drop_listers() {
				  bucket=$1
				  shift
				  holders=$(rc admin policy entities rustfs --policy "$bucket-list" --json |
				    jq -er --arg p "$bucket-list" '.data.policy_mappings[] | select(.policy == $p) | .users[]')
				  for user in $holders; do
				    case " $* " in
				      *" $user "*) ;;
				      *) rc admin user remove rustfs "$user" ;;
				    esac
				  done
				}

				\(strings.Join([for B, USERS in Listers {
					strings.Join(list.Concat([
						["allow_list \(B)"],
						[for U in USERS {
							let AK = (#Env & {consumer: U, key: "access-key"}).out
							let SK = (#Env & {consumer: U, key: "secret-key"}).out
							"add_lister \(B) \"$\(AK)\" \"$\(SK)\""
						}],
						[strings.Join(list.Concat([["drop_listers \(B)"], [for U in USERS {"\"$\((#Env & {consumer: U, key: "access-key"}).out)\""}]]), " ")],
					]), "\n")
				}], "\n"))

				"""
		}
	}.out
}

// #Env is the Job's variable for a consumer's key: SUBSTRATE_ASSETS_ACCESS_KEY
// for substrate-assets' access-key.
#Env: {
	consumer: string
	key:      string
	out:      strings.ToUpper(strings.Replace("\(consumer)_\(key)", "-", "_", -1))
}

// RootKeys are the variables RustFS reads its root user from; the chart
// passes the root Secret to the container whole, with envFrom.
RootKeys: ["RUSTFS_ACCESS_KEY", "RUSTFS_SECRET_KEY"]

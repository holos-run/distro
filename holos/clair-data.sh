#!/usr/bin/env bash
# clair-data.sh carries what Clair knows of flaws to a cluster with no way to the
# internet (README.md, "Clair without the internet").
#
#   clair-data.sh export <cluster> <file.zst>   on a machine with the internet
#                                               Docker and zstd
#   clair-data.sh import <file.zst>             on a machine that reaches the
#                                               cluster, with its kubeconfig in
#                                               KUBECONFIG, and with zstd
#
# export runs the cluster's own version of Clair on the sources that the cluster
# names, from the committed render, and fails, leaving no file, when one source
# fails. import is safe to run again: Clair skips a source it already has. It
# refuses a file with a source older than what Clair has, which Clair would take
# for newer.
#
# import also tells Clair when each source was fetched, which the file says, since
# Clair records nothing of an import. That date, and not the day of the import, is
# the age that the alert and the checks read.
set -euo pipefail

die() {
	echo "clair-data.sh: $*" >&2
	exit 1
}
usage="usage: clair-data.sh export <cluster> <file.zst> | import <file.zst>"
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

# dates writes each source in a file and when it was fetched, as SQL values. Each
# line is one flaw, with both. A source's name goes into SQL, so a line with any
# other character in it is refused.
dates() {
	zstd -dc -- "$1" | LC_ALL=C awk '
		!match($0, /^{"Updater":"[A-Za-z0-9._\/:+ -]+","Fingerprint":/) { bad = 1; exit }
		{
			name = substr($0, 13, RLENGTH - 12 - 16)
			if (name in seen) next
			if (!match($0, /"Date":"[0-9T:.-]+Z"/)) { bad = 1; exit }
			seen[name] = 1
			printf "%s('"'%s','%s'"')", (n++ ? "," : ""), name, substr($0, RSTART + 8, RLENGTH - 9)
		}
		END { if (bad || !n) exit 1 }'
}

export_data() {
	local cluster=$1 out=$2 dir image work sources source has
	dir=$here/deploy/clusters/$cluster/components/clair
	[[ -d $dir ]] || die "$cluster has no clair in the render ($dir)"
	[[ ! -e $out ]] || die "$out exists"
	command -v docker >/dev/null || die "docker is not on PATH"
	command -v zstd >/dev/null || die "zstd is not on PATH"
	"$here/tools.sh" check || die "run tools.sh first"
	PATH=$("$here/tools.sh" bin):$PATH
	image=$(cue export --out text -e 'spec.template.spec.containers[0].image' "$dir/deployment-clair.yaml")
	work=$(cd "$(dirname "$out")" && mktemp -d "$PWD/.clair-data.XXXXXX")
	# shellcheck disable=SC2064
	trap "rm -rf '$work'" EXIT
	cue export --out text -e 'data."config.yaml"' "$dir/configmap-clair.yaml" >"$work/config.yaml"
	sources=$(cue export --out json -e updaters.sets "$work/config.yaml" | tr -d '[]", ')
	chmod 755 "$work"
	chmod 644 "$work/config.yaml"
	# --user, so the file is this user's.
	docker run --rm --user "$(id -u):$(id -g)" --memory 4g \
		-v "$work:/work" --entrypoint /usr/bin/clairctl "$image" \
		--config /work/config.yaml export-updaters --strict --zstd /work/data.zst 2>&1 |
		tee "$work/log" >&2 || die "a source failed; run it again"
	# clairctl also ends well when it could not write the file, or could not read a
	# source's list. Its log is JSON, and that error is not.
	if grep -v '^{' "$work/log" >&2; then die "clairctl did not write the whole file"; fi
	has=$(dates "$work/data.zst") || die "clairctl wrote no whole file"
	for source in $sources; do
		[[ $has == *"('$source"* ]] || die "the file has nothing from $source; run it again"
	done
	mv "$work/data.zst" "$out"
	echo "wrote $out"
}

sql() {
	kubectl -n clair exec -i clair-db-1 -c postgres -- psql -d clair -v ON_ERROR_STOP=1 -qAt
}

import_data() {
	local in=$1 fetched older
	[[ -r $in ]] || die "cannot read $in"
	command -v zstd >/dev/null || die "zstd is not on PATH"
	fetched=$(dates "$in") || die "$in is not a file that export wrote"
	older=$(sql <<-SQL
		SELECT string_agg(name, ', ') FROM (VALUES $fetched) AS file (name, fetched)
		JOIN updater_status ON updater_name = name WHERE last_success > fetched::timestamptz;
	SQL
	) || die "cannot read what Clair has"
	[[ -z $older ]] || die "the file is older than what Clair has of: $older"
	kubectl -n clair exec -i deploy/clair -c clair -- \
		clairctl --config /config/config.yaml import-updaters --zstd - <"$in" ||
		die "the import failed; run it again, and it goes on where it stopped"
	sql <<-SQL
		INSERT INTO updater_status (updater_name, last_attempt, last_success, last_run_succeeded)
		SELECT name, now(), fetched::timestamptz, true FROM (VALUES $fetched) AS file (name, fetched)
		ON CONFLICT (updater_name) DO UPDATE
		SET last_attempt = now(), last_run_succeeded = true, last_success = excluded.last_success;
		SELECT count(*) || ' sources, the oldest of ' || min(last_success) FROM updater_status;
	SQL
}

case ${1-} in
export)
	[[ $# -eq 3 ]] || die "$usage"
	export_data "$2" "$3"
	;;
import)
	[[ $# -eq 2 ]] || die "$usage"
	import_data "$2"
	;;
*) die "$usage" ;;
esac

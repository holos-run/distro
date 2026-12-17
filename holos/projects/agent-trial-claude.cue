package projects

// agent-trial-claude is noor.haddad's second claim in the trial of the Holos
// Console agent (projects/agent-trial.cue), where an agent noor.haddad
// drives installs the Holos Console agent. It opts in to nothing. The name
// is invented.
projects: "agent-trial-claude": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "noor.haddad@bank.internal": _
}

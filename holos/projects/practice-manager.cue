package projects

// practice-manager is the second product of the AI-native lifecycle demo
// (AI_Native_Lifecycle_With_Coder on the planning board). owen.brandt owns
// it and holds no role in tax-assistant, so the gate in front of a
// tax-assistant preview turns him away, which the demo shows. It runs
// nothing. The name is invented.
projects: "practice-manager": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "owen.brandt@bank.internal": _
}

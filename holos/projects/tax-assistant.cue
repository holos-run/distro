package projects

// tax-assistant is the product of the AI-native lifecycle demo
// (AI_Native_Lifecycle_With_Coder on the planning board), played by Onyx:
// each pull request on the Onyx fork gets a preview stack here through the
// Holos API, and its product owner reviews it behind the platform's sign-in.
// dana.whitfield, the product owner, is the owner, so the gate admits her.
// priya.raman, the developer who works in a Coder workspace, and lee.chen,
// the engineer who approves the pull request, are editors. owen.brandt, the
// owner of the second product, holds no role here, so the gate turns him
// away (practice-manager.cue). The names are invented.
projects: "tax-assistant": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "dana.whitfield@bank.internal": _
	editors: {
		"priya.raman@bank.internal": _
		"lee.chen@bank.internal":    _
	}
}

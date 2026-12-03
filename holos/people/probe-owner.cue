package people

// probe-owner is a person invented for the owner-leaves-probe test claim on
// marina, its only owner, named by no other claim and with no selector of
// their own, so they leave the cluster when that claim is removed. Both are
// removed again in one change once the proof has run.
people: "probe-owner@example.com": {
	firstName: "Probe"
	lastName:  "Owner"
}

package rendertest

// demoClusters are the clusters that run the preview environments demo: the
// onyx kinds, the persistence layers, the managed data services and the
// Anthropic key the preview kinds' credential names (clusters.cue). treasury
// was rebuilt on SSD to run the same demos as marina.
var demoClusters = map[string]bool{"marina": true, "treasury": true}

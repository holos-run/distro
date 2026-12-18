@extern(embed)
package holos

// _holosAgentRGDs are the vendored definitions, by path from this directory,
// as text, since each file is a header of comments and one document
// (vendor.sh).
_holosAgentRGDs: _ @embed(glob=vendor/*/holos-agent-rgd.yaml, type=text)

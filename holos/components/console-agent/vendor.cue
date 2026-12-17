@extern(embed)
package holos

// _consoleAgentRGDs are the vendored definitions, by path from this
// directory, as text, since each file is a header of comments and one
// document (vendor.sh).
_consoleAgentRGDs: _ @embed(glob=vendor/*/console-agent-rgd.yaml, type=text)

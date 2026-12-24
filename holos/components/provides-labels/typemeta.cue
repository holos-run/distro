@extern(embed)
package holos

// The component's holos API version, from typemeta.yaml, which holos reads
// to choose how to render it (components/taskset.cue).
_TypeMeta:           _ @embed(file=typemeta.yaml)
ComponentAPIVersion: _TypeMeta.apiVersion

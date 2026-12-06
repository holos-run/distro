mkdir -p crd-import && cd crd-import
curl -fsSL -o bundle.yaml https://raw.githubusercontent.com/external-secrets/external-secrets/v0.10.5/deploy/crds/bundle.yaml
awk 'BEGIN {RS="\n---\n"} /name: externalsecrets.external-secrets.io/ {print}' bundle.yaml > crd.yaml
cue export crd.yaml --out json -e '[for v in spec.versions if v.name == "v1beta1" {v.schema.openAPIV3Schema}][0]' > schema.json
cue import -f -p v1beta1 --path '#ExternalSecret:' -o types_gen.cue jsonschema: schema.json
head -n 14 types_gen.cue

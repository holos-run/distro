# The sample Temporal worker of docs/temporal.md. Both images are pinned by
# index digest, resolved with docker buildx imagetools inspect on 2026-12-01:
# golang:1.27 and gcr.io/distroless/static-debian12:nonroot.
FROM golang:1.27@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/worker .

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/worker /worker
USER 65532:65532
ENTRYPOINT ["/worker"]

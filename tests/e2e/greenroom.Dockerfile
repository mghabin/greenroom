# Greenroom built from source, for the end-to-end tests. Build from the repository root.
# Releases use the GoReleaser image instead (ADR-009).
FROM golang:1.27@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=e2e" -o /out/greenroom ./cmd/greenroom

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/greenroom /greenroom
EXPOSE 7357
ENTRYPOINT ["/greenroom"]

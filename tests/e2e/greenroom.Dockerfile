# Greenroom built from source, for the end-to-end tests. Build from the repository root.
# Releases use the GoReleaser image instead (ADR-009).
FROM golang:1.26 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=e2e" -o /out/greenroom ./cmd/greenroom

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/greenroom /greenroom
EXPOSE 7357
ENTRYPOINT ["/greenroom"]

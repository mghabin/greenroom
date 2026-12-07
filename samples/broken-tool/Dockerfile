# Greenroom's deliberately vulnerable sample tool. Build from the repository root:
#   docker build -f samples/broken-tool/Dockerfile -t greenroom-broken-tool .
FROM golang:1.26@sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/broken-tool ./samples/broken-tool

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/broken-tool /broken-tool
EXPOSE 3000
ENTRYPOINT ["/broken-tool"]

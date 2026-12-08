# Greenroom's deliberately vulnerable sample tool. Build from the repository root:
#   docker build -f samples/broken-tool/Dockerfile -t greenroom-broken-tool .
FROM golang:1.27@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/broken-tool ./samples/broken-tool

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/broken-tool /broken-tool
EXPOSE 3000
ENTRYPOINT ["/broken-tool"]

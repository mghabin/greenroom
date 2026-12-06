# Greenroom's deliberately vulnerable sample tool. Build from the repository root:
#   docker build -f samples/broken-tool/Dockerfile -t greenroom-broken-tool .
FROM golang:1.26 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/broken-tool ./samples/broken-tool

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/broken-tool /broken-tool
EXPOSE 3000
ENTRYPOINT ["/broken-tool"]

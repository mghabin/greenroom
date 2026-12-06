# The release image (DST-02): the binary GoReleaser built, on distroless
# static, as a non-root user. GoReleaser puts each platform's binary in the
# build context under that platform, as in linux/arm64/greenroom. To build
# Greenroom from source in a container, see tests/e2e/greenroom.Dockerfile.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/greenroom /greenroom
EXPOSE 7357
ENTRYPOINT ["/greenroom"]

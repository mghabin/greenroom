# The release image (DST-02): the binary GoReleaser built, on distroless
# static, as a non-root user. GoReleaser puts each platform's binary in the
# build context under that platform, as in linux/arm64/greenroom. To build
# Greenroom from source in a container, see tests/e2e/greenroom.Dockerfile.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/greenroom /greenroom
# Greenroom's licence and the third-party notices (LGL-04).
COPY LICENSE THIRD_PARTY_NOTICES.txt /usr/share/doc/greenroom/
# In a container, greenroom up listens on every interface so that a published
# port reaches it; it still accepts only loopback host names unless
# --allow-host adds one (CFG-06 sets --addr from the variable).
ENV GREENROOM_ADDR=0.0.0.0:7357
EXPOSE 7357
ENTRYPOINT ["/greenroom"]
CMD ["up"]

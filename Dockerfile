# The hub: one static program with the page inside, and nothing else.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal ./internal
COPY web ./web
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /donutwall . && mkdir /empty

FROM scratch
LABEL org.opencontainers.image.source="https://github.com/The-Donut-Shop/donutwall" \
      org.opencontainers.image.description="Live stats of all your machines on one screen" \
      org.opencontainers.image.licenses="MIT AND BSD-3-Clause AND OFL-1.1"
COPY --from=build /donutwall /bin/donutwall
COPY LICENSE THIRD-PARTY.txt /licenses/
# A new Docker volume takes over the owner of the folder it is mounted on. Without this it would belong to root, and the
# hub could not save anything.
COPY --from=build --chown=1000:1000 /empty /data
ENV PATH=/bin
USER 1000:1000
EXPOSE 8110
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["donutwall", "health"]
ENTRYPOINT ["donutwall"]
CMD ["hub"]

FROM golang:1.26.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY api ./api
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/...

FROM alpine:3.23 AS runtime
RUN mkdir /data /logs && chown 10001:10001 /data /logs
USER 10001:10001
ENV DATA_DIR=/data
ENTRYPOINT ["vyshbuild"]

FROM runtime AS store
COPY --from=build /out/store /usr/local/bin/vyshbuild

FROM runtime AS analyze
COPY --from=build /out/analyze /usr/local/bin/vyshbuild

FROM runtime AS gateway
COPY --from=build /out/gateway /usr/local/bin/vyshbuild

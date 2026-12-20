FROM golang:1.26.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY api ./api
COPY internal ./internal
COPY services ./services
RUN CGO_ENABLED=0 go build -trimpath -o /out/orders ./services/orders/cmd/orders
RUN CGO_ENABLED=0 go build -trimpath -o /out/payments ./services/payments/cmd/payments
RUN CGO_ENABLED=0 go build -trimpath -o /out/gateway ./services/gateway/cmd/gateway

FROM alpine:3.23 AS runtime
USER 10001:10001
ENTRYPOINT ["/app/service"]

FROM runtime AS orders
COPY --from=build /out/orders /app/service

FROM runtime AS payments
COPY --from=build /out/payments /app/service

FROM runtime AS gateway
COPY --from=build /out/gateway /app/service

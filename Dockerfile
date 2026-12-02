FROM golang:1.27.1-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY internal ./internal
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -o /out/plannerd ./cmd/plannerd

FROM alpine:3.21
RUN adduser -D -u 10001 planner
COPY --from=build /out/plannerd /usr/local/bin/plannerd
USER 10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/plannerd"]

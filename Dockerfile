FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/connector .
FROM alpine:3.20
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 app
COPY --from=build /out/connector /app/connector
COPY LICENSE NOTICE.md THIRD_PARTY.md /licenses/plugin/
COPY docs/licenses/ /licenses/dependencies/
USER 10001:10001
EXPOSE 9001
ENTRYPOINT ["/app/connector"]

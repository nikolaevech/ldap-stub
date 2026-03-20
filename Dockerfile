# Stage 1: Build
FROM golang:1.22-alpine AS builder

WORKDIR /src
COPY go.mod .
COPY cmd/ cmd/

RUN go build -ldflags="-s -w" -o /ldap-stub ./cmd/ldap-stub/

# Stage 2: Minimal runtime (~5 MB)
FROM scratch

COPY --from=builder /ldap-stub /ldap-stub

EXPOSE 389

ENTRYPOINT ["/ldap-stub"]
CMD ["--addr=:389"]

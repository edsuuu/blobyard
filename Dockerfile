FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /blobyard ./cmd/blobyard && mkdir /data

FROM gcr.io/distroless/static:nonroot
COPY --from=build /blobyard /blobyard
COPY --from=build --chown=nonroot:nonroot /data /data
VOLUME /data
EXPOSE 9000 9001
# o console escuta só em 127.0.0.1 por padrão: dentro do container precisa abrir
ENTRYPOINT ["/blobyard", "serve", "--data", "/data", "--console", ":9001"]

# The image of the one-off job in render-convert-root-docs.yaml: cxt-admin
# convert-root-docs converts the conversation documents stored in the earlier
# manifest-root format into the format the server reads (RENDER.md, "Converting
# the earlier conversation documents"). It is the image of Dockerfile.migrate
# with another command; the image has no shell, so the command's options come
# from CONVERT_ variables.
FROM golang:1.26.11-alpine@sha256:ae52b5bc6ed045a9ed26ab03dc19327a802a9cc9aa8b27ed57f5c6b60579b0bb AS build
WORKDIR /src
COPY backend/ backend/
RUN cd backend && CGO_ENABLED=0 go build -tags postgres -o /out/cxt-admin ./cmd/cxt-admin

FROM gcr.io/distroless/static-debian12:nonroot@sha256:b7bb25d9f7c31d2bdd1982feb4dafcaf137703c7075dbe2febb41c24212b946f
WORKDIR /app
COPY --from=build /out/cxt-admin /app/cxt-admin
COPY schemas/db/migrations/ /app/migrations/
ENV CXT_MIGRATIONS_DIR=/app/migrations
USER nonroot:nonroot
ENTRYPOINT ["/app/cxt-admin", "convert-root-docs"]

# The image of the cxthub-read-index job in render-cleanup.yaml: cxtd index
# stores the v3 read index of every held document that has none (MCP.md),
# such as those only the v2 index covered before 0189. It is the server image
# of deploy/Dockerfile with another command, and verifies the schema first, so
# it runs only against the database of its release.
FROM golang:1.26.11-alpine@sha256:ae52b5bc6ed045a9ed26ab03dc19327a802a9cc9aa8b27ed57f5c6b60579b0bb AS build
WORKDIR /src
COPY backend/ backend/
RUN cd backend && CGO_ENABLED=0 go build -tags postgres -o /out/cxtd ./cmd/cxtd

FROM gcr.io/distroless/static-debian12:nonroot@sha256:b7bb25d9f7c31d2bdd1982feb4dafcaf137703c7075dbe2febb41c24212b946f
WORKDIR /app
COPY --from=build /out/cxtd /app/cxtd
COPY --from=build /src/backend/internal/domain/legacy_native_float64/ /usr/share/doc/cxthub/legacy-native-float64/
COPY schemas/db/migrations/ /app/migrations/
ENV CXT_MIGRATIONS_DIR=/app/migrations
ENV CXT_REQUIRE_POSTGRES=1
ENV GOMEMLIMIT=400MiB
USER nonroot:nonroot
ENTRYPOINT ["/app/cxtd", "index"]

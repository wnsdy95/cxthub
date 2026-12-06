# The image of the one-off job in render-cleanup.yaml: psql runs
# schemas/db/cleanup/cleanup_measure.sql and cleanup_delete.sql as the account
# in CXT_POSTGRES_DSN (cleanup.sh). The scripts are the ones in this build's
# commit.
FROM postgres:16-alpine@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d
COPY schemas/db/cleanup/ /cleanup/
COPY deploy/cleanup.sh /cleanup/run.sh
USER postgres
ENTRYPOINT ["sh", "/cleanup/run.sh"]

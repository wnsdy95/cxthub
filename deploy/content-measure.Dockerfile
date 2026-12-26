# The image of the one-off jobs in render-content-measure.yaml and
# render-activation-funnel.yaml: psql runs the
# read-only measurements of schemas/db/maintenance/*.sql as the account in
# CXT_POSTGRES_DSN (content-measure.sh). The scripts are the ones in this
# build's commit.
FROM postgres:16-alpine@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d
COPY schemas/db/maintenance/ /measure/
COPY deploy/content-measure.sh /measure/run.sh
USER postgres
ENTRYPOINT ["sh", "/measure/run.sh"]

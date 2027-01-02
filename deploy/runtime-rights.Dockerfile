# The image of the one-off job in render-runtime-rights.yaml: psql runs the
# rights scripts of migration 0062, of migrations 0161 to 0170 and of migrations 0172, 0173, 0175, 0176, 0179, 0180, 0181, 0182, 0184, 0187, 0189, 0190, 0192, 0193, 0195, 0196, 0197, 0198, 0199, 0200, 0201, 0202, 0206, 0207, 0208, 0209, 0210, 0211, 0212, 0213, 0214, 0216 and 0217 as
# CXT_POSTGRES_DSN, the database's default account (runtime-rights.sh). The
# scripts are the ones in this build's commit.
FROM postgres:16-alpine@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d
COPY schemas/db/runtime_rights/0062.sql /runtime_rights/0062.sql
COPY schemas/db/runtime_rights/0161_0170.sql /runtime_rights/0161_0170.sql
COPY schemas/db/runtime_rights/0172.sql /runtime_rights/0172.sql
COPY schemas/db/runtime_rights/0173.sql /runtime_rights/0173.sql
COPY schemas/db/runtime_rights/0175.sql /runtime_rights/0175.sql
COPY schemas/db/runtime_rights/0176.sql /runtime_rights/0176.sql
COPY schemas/db/runtime_rights/0179.sql /runtime_rights/0179.sql
COPY schemas/db/runtime_rights/0180.sql /runtime_rights/0180.sql
COPY schemas/db/runtime_rights/0181.sql /runtime_rights/0181.sql
COPY schemas/db/runtime_rights/0182.sql /runtime_rights/0182.sql
COPY schemas/db/runtime_rights/0184.sql /runtime_rights/0184.sql
COPY schemas/db/runtime_rights/0187.sql /runtime_rights/0187.sql
COPY schemas/db/runtime_rights/0189.sql /runtime_rights/0189.sql
COPY schemas/db/runtime_rights/0190.sql /runtime_rights/0190.sql
COPY schemas/db/runtime_rights/0192.sql /runtime_rights/0192.sql
COPY schemas/db/runtime_rights/0193.sql /runtime_rights/0193.sql
COPY schemas/db/runtime_rights/0195.sql /runtime_rights/0195.sql
COPY schemas/db/runtime_rights/0196.sql /runtime_rights/0196.sql
COPY schemas/db/runtime_rights/0197.sql /runtime_rights/0197.sql
COPY schemas/db/runtime_rights/0198.sql /runtime_rights/0198.sql
COPY schemas/db/runtime_rights/0199.sql /runtime_rights/0199.sql
COPY schemas/db/runtime_rights/0200.sql /runtime_rights/0200.sql
COPY schemas/db/runtime_rights/0201.sql /runtime_rights/0201.sql
COPY schemas/db/runtime_rights/0202.sql /runtime_rights/0202.sql
COPY schemas/db/runtime_rights/0206.sql /runtime_rights/0206.sql
COPY schemas/db/runtime_rights/0207.sql /runtime_rights/0207.sql
COPY schemas/db/runtime_rights/0208.sql /runtime_rights/0208.sql
COPY schemas/db/runtime_rights/0209.sql /runtime_rights/0209.sql
COPY schemas/db/runtime_rights/0210.sql /runtime_rights/0210.sql
COPY schemas/db/runtime_rights/0211.sql /runtime_rights/0211.sql
COPY schemas/db/runtime_rights/0212.sql /runtime_rights/0212.sql
COPY schemas/db/runtime_rights/0213.sql /runtime_rights/0213.sql
COPY schemas/db/runtime_rights/0214.sql /runtime_rights/0214.sql
COPY schemas/db/runtime_rights/0216.sql /runtime_rights/0216.sql
COPY schemas/db/runtime_rights/0217.sql /runtime_rights/0217.sql
COPY deploy/runtime-rights.sh /runtime_rights/run.sh
USER postgres
ENTRYPOINT ["sh", "/runtime_rights/run.sh"]

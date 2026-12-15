-- v6: remove container/image/exec capability (CR-002, deferred to stage-extra)

DROP TABLE IF EXISTS container_execs;
DROP TABLE IF EXISTS containers;
DROP TABLE IF EXISTS images;
ALTER TABLE projects DROP COLUMN container_config;

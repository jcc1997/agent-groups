#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
actual=$(sqlite3 -batch -bail :memory: <<'SQL'
CREATE TABLE tasks(id,requirement_id,owner_agent_id,status,updated_at);
CREATE TABLE requirements(id,project_id,owner_agent_id);
CREATE TABLE agents(id,status);
CREATE TABLE task_notes(task_id,created_at);
INSERT INTO requirements VALUES ('r','p','lead'),('other','q','lead');
INSERT INTO agents VALUES ('w','idle'),('s','stopped');
INSERT INTO tasks VALUES
 ('stale','r','w','in_progress',datetime('now','-13 hours')),
 ('fresh','r','w','in_progress',datetime('now','-1 hour')),
 ('other','other','w','in_progress',datetime('now','-1 hour')),
 ('done','r','w','done',datetime('now','-1 hour')),
 ('blocked','r','w','blocked',datetime('now')),
 ('stopped','r','s','in_progress',datetime('now')),
 ('recent','r','w','in_progress',datetime('now'));
INSERT INTO task_notes VALUES ('fresh',datetime('now'));
.parameter set :project p
.read bootstrap-watch.sql
SQL
)
expected='lead|w|stale|in_progress|idle|780
lead|w|blocked|blocked|idle|0
lead|s|stopped|in_progress|stopped|0'
[[ "$actual" == "$expected" ]] || { echo "$actual"; exit 1; }
echo "bootstrap-watch OK"

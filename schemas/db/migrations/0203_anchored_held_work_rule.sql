SET LOCAL lock_timeout='5s';

-- 0203: a session report may link a commit by the files the session wrote.
--
-- cxt links a commit that no session made, and that changed every file of
-- the repository a session's writing calls named since its last link, to
-- the end of that session's last such turn: the work was committed later, by
-- hand or by another tool. The report names it with the rule
-- 'holds-written-files', which the commit index of reports
-- (anchored_session_commits, 0161) did not take.
--
-- The check on anchored_session_commits.rule is replaced by one that takes
-- the three rules. Every row the old check took is taken by the new one, so
-- the new check is added NOT VALID (a short ACCESS EXCLUSIVE lock, no read of
-- the table) and then validated, which reads the table once under a SHARE
-- UPDATE EXCLUSIVE lock that lets reads and writes go on. No row changes.

ALTER TABLE anchored_session_commits
    DROP CONSTRAINT anchored_session_commits_rule_check;

ALTER TABLE anchored_session_commits
    ADD CONSTRAINT anchored_session_commits_rule_check
    CHECK (rule IN ('printed-number', 'same-folder-and-time', 'holds-written-files')) NOT VALID;

ALTER TABLE anchored_session_commits
    VALIDATE CONSTRAINT anchored_session_commits_rule_check;

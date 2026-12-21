SET LOCAL lock_timeout='5s';

-- 0205: whether other readers are told the names of a person's computers.
--
-- cxt reports the name of the computer it runs on (the machine label) with
-- each session, worktree list and collector report, and a computer's name
-- often holds its owner's real name. The server keeps what was reported and
-- decides when it is read who is told it: the uploader always, any other
-- reader only while the uploader's show_computer_name is on. It is off by
-- default, and holds for everything the person uploaded, before and after it
-- is changed; no stored report is rewritten.
--
-- In place of a hidden name another reader is told an identifier keyed with
-- computer_key, a random key of the person that never leaves the server, so
-- that the person's computers can still be told apart and a common name
-- cannot be guessed from the identifier. gen_random_uuid() is volatile, so
-- adding the column gives every existing row its own key, which rewrites
-- users once under the ACCESS EXCLUSIVE lock ALTER TABLE takes.
--
-- computer_numbers numbers each computer of the person, in the order the
-- server first saw it, so that a reader can tell "alex's computer" from
-- "alex's computer 2". It maps the computer's keyed digest (the first 12
-- hexadecimal digits of HMAC-SHA256 under computer_key of "computer", a zero
-- byte and the machine label) to its number, so it holds no name. A number
-- is never changed or reused. The server numbers a computer when it is first
-- uploaded from; this migration numbers the computers already known, by the
-- first session uploaded from each and the first report of each collector
-- (cloud sessions are not computers), ties in the order of their digests.
--
-- Rights on users are given on the whole table: the new columns need none.

ALTER TABLE users
    ADD COLUMN show_computer_name BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN computer_key UUID NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN computer_numbers JSONB NOT NULL DEFAULT '{}'::jsonb
        CHECK (jsonb_typeof(computer_numbers) = 'object');

WITH seen AS (
    SELECT uploader AS account, body->>'machine' AS machine, min(created_at) AS first_seen
    FROM anchored_sessions
    WHERE coalesce(body->>'machine', '') <> ''
    GROUP BY 1, 2
    UNION ALL
    SELECT account, machine, min(heard_at)
    FROM reported_collectors
    WHERE machine <> '' AND cloud_session = ''
    GROUP BY 1, 2
), digests AS (
    SELECT users.id,
           substr(encode(hmac('\x636f6d707574657200'::bytea || convert_to(seen.machine, 'UTF8'),
                              uuid_send(users.computer_key), 'sha256'), 'hex'), 1, 12) AS digest,
           min(seen.first_seen) AS first_seen
    FROM seen JOIN users ON users.id = seen.account
    GROUP BY 1, 2
), numbered AS (
    SELECT id, jsonb_object_agg(digest, number) AS numbers
    FROM (SELECT id, digest, row_number() OVER (PARTITION BY id ORDER BY first_seen, digest) AS number
          FROM digests) AS ordered
    GROUP BY id
)
UPDATE users SET computer_numbers = numbered.numbers
FROM numbered
WHERE users.id = numbered.id;

-- name: ListModuleSwitches :many
SELECT name, is_on, change_number, changed_at
FROM module_switches
ORDER BY name;

-- name: GetModuleSwitch :one
SELECT name, is_on, change_number, changed_at
FROM module_switches
WHERE name = sqlc.arg(name);

-- Each change is one statement, so two at once cannot count as one. A module that already is what it
-- should be changes nothing and returns no row.
-- name: TurnModuleOn :one
INSERT INTO module_switches (name, is_on, change_number, changed_at)
VALUES (sqlc.arg(name), TRUE, 1, sqlc.arg(changed_at))
ON CONFLICT (name) DO UPDATE SET
    is_on = TRUE,
    change_number = module_switches.change_number + 1,
    changed_at = excluded.changed_at
WHERE NOT module_switches.is_on
RETURNING name, is_on, change_number, changed_at;

-- name: TurnModuleOff :one
UPDATE module_switches
SET is_on = FALSE, change_number = change_number + 1, changed_at = sqlc.arg(changed_at)
WHERE name = sqlc.arg(name) AND is_on
RETURNING name, is_on, change_number, changed_at;

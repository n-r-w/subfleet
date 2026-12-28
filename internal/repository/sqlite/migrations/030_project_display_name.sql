-- +goose Up

-- Keep the user's label independent of registry refreshes and checkout paths.
ALTER TABLE projects ADD COLUMN display_name TEXT;

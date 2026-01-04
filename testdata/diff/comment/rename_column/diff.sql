ALTER TABLE employee DROP COLUMN first_name;

ALTER TABLE employee ADD COLUMN name text NOT NULL;

COMMENT ON COLUMN employee.name IS 'RENAME OF employee.first_name';

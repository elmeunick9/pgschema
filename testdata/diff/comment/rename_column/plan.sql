ALTER TABLE employee RENAME COLUMN first_name TO name;

COMMENT ON COLUMN employee.name IS 'RENAME OF employee.first_name';

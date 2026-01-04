CREATE TABLE employee (
    id SERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    last_name TEXT NOT NULL
);

COMMENT ON COLUMN employee.name IS 'RENAME OF employee.first_name';

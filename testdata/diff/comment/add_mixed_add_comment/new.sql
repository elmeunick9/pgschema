CREATE TABLE users (
    id SERIAL PRIMARY KEY,
    name VARCHAR(100) NOT NULL
);

ALTER TABLE users ADD COLUMN email VARCHAR(255) NOT NULL;

COMMENT ON COLUMN users.email IS 'User email address';

CREATE TABLE products (
    id SERIAL PRIMARY KEY,
    title VARCHAR(200) NOT NULL
);

COMMENT ON TABLE products IS 'Products table';

CREATE TYPE mood AS ENUM ('happy', 'sad');
COMMENT ON TYPE mood IS 'User mood enum';

CREATE INDEX idx_users_email ON users(email);
COMMENT ON INDEX idx_users_email IS 'Index for users email';

CREATE VIEW users_view AS
SELECT id, name, email FROM users;

COMMENT ON VIEW users_view IS 'View of users with email';

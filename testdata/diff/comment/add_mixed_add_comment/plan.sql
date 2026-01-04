CREATE TYPE mood AS ENUM (
    'happy',
    'sad'
);

COMMENT ON TYPE mood IS 'User mood enum';

CREATE TABLE IF NOT EXISTS products (
    id SERIAL,
    title varchar(200) NOT NULL,
    CONSTRAINT products_pkey PRIMARY KEY (id)
);

COMMENT ON TABLE products IS 'Products table';

ALTER TABLE users ADD COLUMN email varchar(255) NOT NULL;

COMMENT ON COLUMN users.email IS 'User email address';

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_users_email ON users (email);

-- pgschema:wait
SELECT 
    COALESCE(i.indisvalid, false) as done,
    CASE 
        WHEN p.blocks_total > 0 THEN p.blocks_done * 100 / p.blocks_total
        ELSE 0
    END as progress
FROM pg_class c
LEFT JOIN pg_index i ON c.oid = i.indexrelid
LEFT JOIN pg_stat_progress_create_index p ON c.oid = p.index_relid
WHERE c.relname = 'idx_users_email';

COMMENT ON INDEX idx_users_email IS 'Index for users email';

CREATE OR REPLACE VIEW users_view AS
 SELECT id,
    name,
    email
   FROM users;

COMMENT ON VIEW users_view IS 'View of users with email';

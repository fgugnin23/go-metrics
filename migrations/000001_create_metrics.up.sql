CREATE TABLE metrics (
    type VARCHAR(7) NOT NULL,
    id VARCHAR(255) NOT NULL,
    value DOUBLE PRECISION,
    delta BIGINT,
    PRIMARY KEY (type, id),
    CHECK (
        (type = 'gauge' AND value IS NOT NULL AND delta IS NULL) OR
        (type = 'counter' AND delta IS NOT NULL AND value IS NULL)
    )
);

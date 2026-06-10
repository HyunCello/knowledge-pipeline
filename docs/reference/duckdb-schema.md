# DuckDB 스키마 정의

> hyuncello-kg DuckDB 단일 파일 스키마

## 테이블 정의

```sql
-- nodes
CREATE TABLE nodes (
    id              VARCHAR PRIMARY KEY,
    type            VARCHAR,
    description     VARCHAR,
    source          VARCHAR DEFAULT 'unknown',
    category        VARCHAR DEFAULT 'unstructured',
    confidence      DOUBLE DEFAULT 0.5,
    rank            VARCHAR DEFAULT 'normal',
    created_by      VARCHAR DEFAULT 'llm_extract',
    source_uri      VARCHAR,
    valid_from      BIGINT,
    valid_to        BIGINT DEFAULT 0,
    provenance      JSON,
    aliases         VARCHAR[],
    merge_count    INTEGER DEFAULT 0
);

-- edges
CREATE TABLE edges (
    id              VARCHAR PRIMARY KEY,
    source_id       VARCHAR,
    target_id       VARCHAR,
    relation        VARCHAR,
    weight          DOUBLE DEFAULT 1.0,
    description     VARCHAR,
    source          VARCHAR DEFAULT 'unknown',
    category        VARCHAR DEFAULT 'unstructured',
    confidence      DOUBLE DEFAULT 0.5,
    rank            VARCHAR DEFAULT 'normal',
    created_by      VARCHAR DEFAULT 'llm_extract',
    source_uri      VARCHAR,
    valid_from      BIGINT,
    valid_to        BIGINT DEFAULT 0,
    provenance      JSON,
    conflict_resolution VARCHAR DEFAULT 'no_conflict',
    competing       JSON
);

-- vdb (벡터 통합)
CREATE TABLE vdb (
    chunk_id        VARCHAR PRIMARY KEY,
    source_node_id  VARCHAR,
    source          VARCHAR,
    content         VARCHAR,
    embedding       FLOAT[1024],
    created_at      BIGINT,
    doc_id          VARCHAR,
    chunk_index     INTEGER
);
```

## 인덱스

```sql
CREATE INDEX idx_nodes_source ON nodes(source);
CREATE INDEX idx_nodes_type ON nodes(type);
CREATE INDEX idx_nodes_valid ON nodes(valid_from, valid_to);
CREATE INDEX idx_edges_source_id ON edges(source_id);
CREATE INDEX idx_edges_target_id ON edges(target_id);
CREATE INDEX idx_vdb_source ON vdb(source);
```

## Provenance 기본값

- linear: category=structured, confidence=0.90, rank=preferred
- notion: category=structured, confidence=0.85, rank=preferred
- obsidian: category=semi_structured, confidence=0.80, rank=normal
- slack: category=unstructured, confidence=0.65, rank=normal
- hermes: category=unstructured, confidence=0.70, rank=normal
- manual: category=structured, confidence=0.95, rank=preferred

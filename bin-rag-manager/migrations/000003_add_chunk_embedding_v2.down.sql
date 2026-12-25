-- 000003_add_chunk_embedding_v2.down.sql
ALTER TABLE rag_rags DROP COLUMN IF EXISTS embedding_ready_model;
ALTER TABLE rag_chunks DROP COLUMN IF EXISTS embedding_v2_model;
ALTER TABLE rag_chunks DROP COLUMN IF EXISTS embedding_v2;

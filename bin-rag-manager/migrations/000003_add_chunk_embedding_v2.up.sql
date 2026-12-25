-- 000003_add_chunk_embedding_v2.up.sql
-- Vectors of the current embedding model live in embedding_v2, marked with the model that
-- produced them. The old embedding column is kept and no longer read.
ALTER TABLE rag_chunks ADD COLUMN IF NOT EXISTS embedding_v2 vector(768);
ALTER TABLE rag_chunks ADD COLUMN IF NOT EXISTS embedding_v2_model TEXT;

-- The model for which every chunk of the rag has been converted.
ALTER TABLE rag_rags ADD COLUMN IF NOT EXISTS embedding_ready_model TEXT;

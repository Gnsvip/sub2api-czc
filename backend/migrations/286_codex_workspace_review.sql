-- Only task selection and verified workspace metadata. No OAuth payloads.
ALTER TABLE openai_excel_login_tasks ADD COLUMN IF NOT EXISTS workspace_review JSONB NOT NULL DEFAULT '{}';

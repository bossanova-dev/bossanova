-- +goose Up
CREATE TABLE proof_page_links (
    repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    pr_number INTEGER NOT NULL,
    head_sha TEXT NOT NULL,
    page_url TEXT NOT NULL,
    published_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    PRIMARY KEY (repo_id, pr_number, head_sha)
);

CREATE INDEX idx_proof_page_links_repo_id_pr_number_published_at ON proof_page_links(repo_id, pr_number, published_at);

-- +goose Down
DROP INDEX idx_proof_page_links_repo_id_pr_number_published_at;
DROP TABLE proof_page_links;

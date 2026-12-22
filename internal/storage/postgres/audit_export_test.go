package postgres

// InsertAudit exposes insertAudit, the write path of every audit row, to the external tests
// (V3-5i-audit F1), so a test of commit order goes through the same statements as production.
var InsertAudit = insertAudit

CREATE TABLE line_inbox (
 event_id TEXT PRIMARY KEY CHECK (length(event_id) BETWEEN 1 AND 128),
 command TEXT NOT NULL CHECK (command IN ('วันนี้','บันทึก','รายงาน','ช่วยเหลือ','unknown')),
 sender_id TEXT NOT NULL,
 reply_token TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','processing','done','ignored','expired','ambiguous','failed')),
 received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 next_dispatch_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 claim_id UUID,
 lease_until TIMESTAMPTZ,
 attempts INTEGER NOT NULL DEFAULT 0,
 finished_at TIMESTAMPTZ
);
CREATE INDEX line_inbox_pending_idx ON line_inbox(next_dispatch_at) WHERE status IN ('pending','processing');
CREATE INDEX line_inbox_retention_idx ON line_inbox(finished_at);

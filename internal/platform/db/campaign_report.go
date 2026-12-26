package db

// Báo cáo chiến dịch (idea-crm.md §7): MỘT câu SELECT, nên mọi số cùng một thời điểm. Viết tay vì sqlc không đọc
// được "AS MATERIALIZED" (để kiểm đích một lần mỗi người, không phải mỗi lần CTE được dùng).

import (
	"context"
	"fmt"
)

// CampaignReportQuery says what to count.
type CampaignReportQuery struct {
	CampaignID int64
	// Goal event and, when Key is set, the property it must have. Name "" = no
	// goal.
	Name, Key, Detail string
	// Window is how long after the decision the goal counts, in millis.
	Window int64
	Now    int64
	// Cutoff: decisions before it have lost their events.
	Cutoff int64
}

// CampaignReportRow is one bucket of people. Section "group": Key is sent,
// control, waiting or blocked (with Reason). Section "inapp" / "push", people of
// the sent group only: Key is acted, shown, unknown, waiting or lost (with
// Reason). Measured people have a finished window with all its events.
type CampaignReportRow struct {
	Section, Key, Reason             string
	People, Measured, Converted      int64
	StillOpen, BeyondEventsRetention int64
}

const campaignReportSQL = `
WITH assigned AS (
  SELECT e.user_id,
    MIN(CASE WHEN e.state = 'sent' THEN e.decided_at END) AS sent_at,
    MIN(CASE WHEN e.state = 'control' THEN e.decided_at END) AS control_at,
    MAX(e.state = 'waiting') AS waiting,
    MAX(CASE WHEN e.state = 'blocked' THEN printf('%020d', e.id) || e.reason END) AS blocked
  FROM campaign_entries e JOIN users u ON u.id = e.user_id
  WHERE e.campaign_id = ?1 AND e.test = 0 AND u.demo = 0
    AND NOT EXISTS (SELECT 1 FROM test_accounts t WHERE t.user_id = e.user_id)
  GROUP BY e.user_id
), grouped AS (
  SELECT user_id,
    CASE WHEN sent_at IS NOT NULL AND (control_at IS NULL OR sent_at <= control_at) THEN 'sent'
      WHEN control_at IS NOT NULL THEN 'control' WHEN waiting THEN 'waiting' ELSE 'blocked' END AS grp,
    COALESCE(MIN(sent_at, control_at), sent_at, control_at, 0) AS at,
    COALESCE(substr(blocked, 21), '') AS blocked_reason
  FROM assigned
), people AS MATERIALIZED (
  SELECT user_id, grp,
    CASE WHEN grp = 'blocked' THEN blocked_reason ELSE '' END AS reason,
    at > 0 AND at >= ?7 AND at + ?5 < ?6 AS measured,
    at > 0 AND at >= ?7 AND at + ?5 >= ?6 AS still_open,
    at > 0 AND at < ?7 AS old,
    at > 0 AND ?2 <> '' AND EXISTS (SELECT 1 FROM events v
      WHERE v.user_id = grouped.user_id AND v.name = ?2 AND v.occurred_at BETWEEN grouped.at AND grouped.at + ?5
        AND (?3 = '' OR json_extract(v.properties, '$.' || ?3) = ?4)) AS did
  FROM grouped
), channels AS (
  SELECT m.channel AS channel, p.measured AS measured, p.did AS did,
    MAX(m.clicked_at > 0) AS acted,
    MAX(m.clicked_at > 0 OR CASE m.channel WHEN 'push' THEN m.sent_at > 0 ELSE m.shown_at > 0 OR m.dismissed_at > 0 END) AS shown,
    MAX(m.push_error = 'unknown' AND m.sent_at = 0 AND m.cancelled_at = 0 AND m.send_state = 'done') AS unsure,
    MAX(CASE m.channel WHEN 'push' THEN m.send_state IN ('queued', 'sending')
      ELSE m.cancelled_at = 0 AND m.expires_at > ?6 END) AS waiting,
    MAX(printf('%020d', m.created_at) || CASE WHEN m.cancel_reason = '' THEN 'expired' ELSE m.cancel_reason END) AS lost
  FROM campaign_messages m JOIN people p ON p.user_id = m.user_id AND p.grp = 'sent'
  WHERE m.campaign_id = ?1 AND m.test = 0
  GROUP BY m.user_id, m.channel
), outcomes AS (
  SELECT channel, measured, did,
    CASE WHEN acted THEN 'acted' WHEN shown THEN 'shown' WHEN unsure THEN 'unknown' WHEN waiting THEN 'waiting' ELSE 'lost' END AS outcome,
    CASE WHEN acted OR shown OR unsure OR waiting THEN '' ELSE substr(lost, 21) END AS reason
  FROM channels
)
SELECT 'group', grp, reason, COUNT(*), SUM(measured), SUM(measured AND did), SUM(still_open), SUM(old)
FROM people GROUP BY grp, reason
UNION ALL
SELECT channel, outcome, reason, COUNT(*), SUM(measured), SUM(measured AND did), 0, 0
FROM outcomes GROUP BY channel, outcome, reason
ORDER BY 1, 2, 3`

// CampaignReport reads the buckets of one campaign from the read pool.
func (d *DB) CampaignReport(ctx context.Context, q CampaignReportQuery) ([]CampaignReportRow, error) {
	rows, err := d.Read.QueryContext(ctx, campaignReportSQL, q.CampaignID, q.Name, q.Key, q.Detail, q.Window, q.Now, q.Cutoff)
	if err != nil {
		return nil, fmt.Errorf("campaign report: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []CampaignReportRow
	for rows.Next() {
		var r CampaignReportRow
		if err := rows.Scan(&r.Section, &r.Key, &r.Reason, &r.People, &r.Measured, &r.Converted, &r.StillOpen, &r.BeyondEventsRetention); err != nil {
			return nil, fmt.Errorf("campaign report row: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("campaign report: %w", err)
	}
	return out, nil
}

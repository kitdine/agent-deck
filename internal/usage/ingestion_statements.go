package usage

import (
	"context"
	"database/sql"
)

type ingestionExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

const lookupUsageEventSQL = `SELECT e.source_path,CASE WHEN f.path IS NULL OR f.changed_at<0 THEN 0 ELSE 1 END,e.event_at,e.model,COALESCE(e.turn_index,0),e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_creation_tokens,e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens,p.facts_json,e.source_offset FROM usage_events e LEFT JOIN usage_source_files f ON f.path=e.source_path LEFT JOIN usage_request_facts p ON p.event_key=e.event_key WHERE e.event_key=?`
const lookupUnresolvedReplaySQL = `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence
  WHERE client=? AND kind='pending' AND source_path=? AND candidate_key=?
  AND EXISTS(SELECT 1 FROM json_each(old_keys) WHERE value=?))`
const upsertUsageEventSQL = `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,turn_index,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens,source_path,source_offset)VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(event_key) DO UPDATE SET event_at=excluded.event_at,model=excluded.model,turn_index=excluded.turn_index,input_tokens=excluded.input_tokens,cached_input_tokens=excluded.cached_input_tokens,output_tokens=excluded.output_tokens,cache_read_tokens=excluded.cache_read_tokens,cache_creation_tokens=excluded.cache_creation_tokens,cache_write_5m_tokens=excluded.cache_write_5m_tokens,cache_write_1h_tokens=excluded.cache_write_1h_tokens,cache_write_tokens=excluded.cache_write_tokens,source_path=excluded.source_path,source_offset=excluded.source_offset WHERE (usage_events.event_at,usage_events.model,usage_events.turn_index,usage_events.input_tokens,usage_events.cached_input_tokens,usage_events.output_tokens,usage_events.cache_read_tokens,usage_events.cache_creation_tokens,usage_events.cache_write_5m_tokens,usage_events.cache_write_1h_tokens,usage_events.cache_write_tokens,usage_events.source_path,usage_events.source_offset) IS NOT (excluded.event_at,excluded.model,excluded.turn_index,excluded.input_tokens,excluded.cached_input_tokens,excluded.output_tokens,excluded.cache_read_tokens,excluded.cache_creation_tokens,excluded.cache_write_5m_tokens,excluded.cache_write_1h_tokens,excluded.cache_write_tokens,excluded.source_path,excluded.source_offset)`
const upsertRequestFactsSQL = `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,?)
ON CONFLICT(event_key) DO UPDATE SET facts_json=excluded.facts_json`

// replaceUsageEventSQL corrects a counted record of a database source under
// its key. Unlike the upsert it also moves the record to its current session.
const replaceUsageEventSQL = `UPDATE usage_events SET session_id=?,event_id=?,event_at=?,model=?,turn_index=?,
  input_tokens=?,cached_input_tokens=?,output_tokens=?,cache_read_tokens=?,cache_creation_tokens=?,
  cache_write_5m_tokens=?,cache_write_1h_tokens=?,cache_write_tokens=?,source_path=?,source_offset=?
  WHERE event_key=? AND client=?`

// saveLogicalSourceSQL never lets another client, kind or lineage take over a
// key. The earliest known session start wins, as for files.
const saveLogicalSourceSQL = `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,session_started_at,
  parser_version,imported,replaced,client,source_kind,format_id,adapter_cursor,changed_at)
  VALUES(?,?,?,?,'',?,?,?,?,?,?,?,?,?,0)
  ON CONFLICT(path) DO UPDATE SET session_id=excluded.session_id,parser_version=excluded.parser_version,
    session_started_at=CASE WHEN excluded.session_started_at='' OR (usage_source_files.session_started_at<>''
      AND usage_source_files.session_started_at<excluded.session_started_at) THEN usage_source_files.session_started_at ELSE excluded.session_started_at END,
    imported=usage_source_files.imported+excluded.imported,replaced=usage_source_files.replaced+excluded.replaced,
    format_id=excluded.format_id,adapter_cursor=excluded.adapter_cursor,changed_at=0
  WHERE usage_source_files.client=excluded.client AND usage_source_files.source_kind=excluded.source_kind
    AND usage_source_files.identity=excluded.identity`
const backfillRequestFactsSQL = `INSERT INTO usage_request_facts(event_key,facts_json) SELECT event_key,? FROM usage_events
WHERE event_key=? AND source_path=? AND event_at=? AND model=? AND input_tokens=? AND cached_input_tokens=? AND output_tokens=? AND cache_read_tokens=? AND cache_creation_tokens=? AND cache_write_5m_tokens=? AND cache_write_1h_tokens=? AND cache_write_tokens=?
ON CONFLICT(event_key) DO UPDATE SET facts_json=excluded.facts_json WHERE usage_request_facts.facts_json IS NOT excluded.facts_json`
const deleteRequestFactsSQL = `DELETE FROM usage_request_facts WHERE event_key=?`
const lookupToolActivitySQL = `SELECT a.source_path,a.started_at,CASE WHEN f.path IS NULL OR f.changed_at<0 THEN 0 ELSE 1 END FROM usage_tool_calls a LEFT JOIN usage_source_files f ON f.path=a.source_path WHERE a.activity_key=?`
const startToolActivitySQL = `INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,completed_at,status,duration_ms,source_path,source_offset,turn_index,tool_kind,mcp_server,command_read,command_hint) VALUES(?,?,?,?,?,?,NULL,'started',NULL,?,?,?,?,?,?,?) ON CONFLICT(activity_key) DO UPDATE SET client=excluded.client,session_id=excluded.session_id,model=excluded.model,tool_name=excluded.tool_name,started_at=excluded.started_at,completed_at=NULL,status='started',duration_ms=NULL,source_path=excluded.source_path,source_offset=excluded.source_offset,turn_index=excluded.turn_index,tool_kind=excluded.tool_kind,mcp_server=excluded.mcp_server,command_read=excluded.command_read,command_hint=excluded.command_hint`
const deleteToolFilesSQL = `DELETE FROM usage_tool_files WHERE activity_key=?`
const upsertToolFileSQL = `INSERT INTO usage_tool_files(activity_key,path_digest,base_name,wrote) VALUES(?,?,?,?) ON CONFLICT(activity_key,path_digest) DO UPDATE SET base_name=excluded.base_name,wrote=MAX(usage_tool_files.wrote,excluded.wrote)`
const completeToolActivitySQL = `UPDATE usage_tool_calls SET completed_at=?,status=?,duration_ms=?,source_path=? WHERE activity_key=?`

// A replay can finish the same call or supply its later-observed timestamp.
// Terminal status, source ownership, and existing file metadata are retained.
const completeAntigravityToolReplaySQL = `UPDATE usage_tool_calls
SET status=?1,completed_at=COALESCE(completed_at,?2)
WHERE activity_key=?3 AND client='antigravity' AND tool_name=?4 AND started_at=?5
AND (status IN ('','started') OR (status=?1 AND completed_at IS NULL AND ?2 IS NOT NULL))`

// A replay names the model of a call stored without one, or under the
// internal enum a client wrote in place of a name. A stored name stays.
const nameAntigravityToolReplaySQL = `UPDATE usage_tool_calls SET model=?1
WHERE activity_key=?2 AND client='antigravity' AND tool_name=?3 AND started_at=?4
AND (model='' OR substr(model,1,6)='MODEL_')`

// A stored Antigravity turn is step_index + 1. Together with the accepted
// request's source, session and instant it identifies the request's tools.
const nameAntigravityRequestToolsSQL = `UPDATE usage_tool_calls SET model=?1
WHERE (activity_key, tool_name) IN (
  SELECT activity_key, tool_name FROM usage_tool_calls
  WHERE client='antigravity' AND session_id=?2 AND turn_index=?3 AND source_path=?4 AND started_at=?5
)
AND client='antigravity' AND started_at=?5 AND (model='' OR substr(model,1,6)='MODEL_')`

const lookupAntigravityToolRequestModelSQL = `SELECT model FROM usage_events
WHERE event_key=? AND client='antigravity' AND session_id=? AND turn_index=? AND source_path=? AND event_at=?`

type ingestionStatements struct{ statements map[string]*sql.Stmt }

func prepareIngestion(ctx context.Context, tx *sql.Tx) (*ingestionStatements, error) {
	p := &ingestionStatements{statements: make(map[string]*sql.Stmt)}
	for _, q := range []string{lookupUsageEventSQL, lookupUnresolvedReplaySQL, lookupClaudeRequestSQL, registerClaudeRequestSQL, aliasClaudeRequestSQL, appendClaudeCallCorrectionSQL, upsertUsageEventSQL, upsertRequestFactsSQL, deleteRequestFactsSQL, lookupToolActivitySQL, startToolActivitySQL, deleteToolFilesSQL, upsertToolFileSQL, completeToolActivitySQL, completeAntigravityToolReplaySQL, nameAntigravityToolReplaySQL, nameAntigravityRequestToolsSQL, lookupAntigravityToolRequestModelSQL} {
		s, e := tx.PrepareContext(ctx, q)
		if e != nil {
			p.Close()
			return nil, e
		}
		p.statements[q] = s
	}
	return p, nil
}
func (p *ingestionStatements) Close() {
	for _, s := range p.statements {
		s.Close()
	}
}
func (p *ingestionStatements) ExecContext(ctx context.Context, q string, a ...any) (sql.Result, error) {
	return p.statements[q].ExecContext(ctx, a...)
}
func (p *ingestionStatements) QueryRowContext(ctx context.Context, q string, a ...any) *sql.Row {
	return p.statements[q].QueryRowContext(ctx, a...)
}

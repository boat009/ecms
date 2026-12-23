-- +goose Up
-- +goose StatementBegin

-- NFR-3.1: ลำดับและ hash ออกโดย trigger เท่านั้น ผู้เรียกกำหนดเองไม่ได้
CREATE FUNCTION core.audit_chain() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE last record;
BEGIN
  PERFORM pg_advisory_xact_lock(hashtext('core.audit_log'));
  SELECT seq, hash INTO last FROM core.audit_log ORDER BY seq DESC LIMIT 1;
  NEW.seq := coalesce(last.seq, 0) + 1;
  NEW.occurred_at := clock_timestamp();
  NEW.prev_hash := coalesce(last.hash, '\x'::bytea);
  NEW.hash := core.audit_hash(NEW);
  RETURN NEW;
END $$;

CREATE FUNCTION core.audit_hash(r core.audit_log) RETURNS bytea LANGUAGE sql STABLE AS $$
  SELECT sha256(r.prev_hash || convert_to(jsonb_build_array(
    r.seq, extract(epoch FROM r.occurred_at), r.actor_id, r.action, r.entity_type, r.entity_id, r.detail, r.request_id)::text, 'UTF8'))
$$;

CREATE FUNCTION core.verify_audit_chain() RETURNS bigint LANGUAGE sql STABLE AS $$
  SELECT min(seq) FROM (
    SELECT a.seq, a.hash = core.audit_hash(a) AS hash_ok,
           a.prev_hash = coalesce(lag(a.hash) OVER (ORDER BY a.seq), '\x'::bytea) AS link_ok,
           a.seq = row_number() OVER (ORDER BY a.seq) AS seq_ok
    FROM core.audit_log a) c
  WHERE NOT (hash_ok AND link_ok AND seq_ok)
$$;
COMMENT ON FUNCTION core.verify_audit_chain IS 'คืน seq แรกที่ถูกแก้หรือหาย คืน NULL เมื่อครบถ้วน';

CREATE TRIGGER audit_chain BEFORE INSERT ON core.audit_log FOR EACH ROW EXECUTE FUNCTION core.audit_chain();

CREATE FUNCTION core.forbid_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '%.% is append-only', TG_TABLE_SCHEMA, TG_TABLE_NAME USING ERRCODE = 'insufficient_privilege';
END $$;
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON core.audit_log FOR EACH STATEMENT EXECUTE FUNCTION core.forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON cost.budget_ledger FOR EACH STATEMENT EXECUTE FUNCTION core.forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON inventory.stock_movements FOR EACH STATEMENT EXECUTE FUNCTION core.forbid_change();

-- SOD-00: ผู้สร้างห้ามถูกเลือกเป็นผู้อนุมัติหรือลงมติ
CREATE FUNCTION core.enforce_sod00() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE creator uuid;
BEGIN
  SELECT created_by INTO creator FROM core.approval_requests WHERE id = NEW.request_id;
  IF creator IN (NEW.assigned_to, NEW.decided_by) THEN
    RAISE EXCEPTION 'SOD-00: document creator cannot approve it' USING ERRCODE = 'check_violation', CONSTRAINT = 'sod_00';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER sod00 BEFORE INSERT OR UPDATE ON core.approval_slots FOR EACH ROW EXECUTE FUNCTION core.enforce_sod00();

-- SOD-10: System Admin ถือบทบาททางธุรกิจร่วมไม่ได้
CREATE FUNCTION iam.enforce_sod10() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM 1 FROM iam.users WHERE id = NEW.user_id FOR UPDATE;
  IF EXISTS (SELECT 1 FROM iam.user_roles
             WHERE user_id = NEW.user_id AND role_code <> NEW.role_code
               AND 'SYSTEM_ADMIN' IN (role_code, NEW.role_code)) THEN
    RAISE EXCEPTION 'SOD-10: System Admin cannot hold a business role' USING ERRCODE = 'check_violation', CONSTRAINT = 'sod_10';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER sod10 BEFORE INSERT OR UPDATE ON iam.user_roles FOR EACH ROW EXECUTE FUNCTION iam.enforce_sod10();

-- SRS 6.2 ข้อ 4: สายงานเดียวกัน ระดับเท่ากันหรือสูงกว่า และห้ามมอบต่อ
CREATE FUNCTION iam.enforce_delegation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.revoked_at IS NOT NULL THEN RETURN NEW; END IF;
  PERFORM pg_advisory_xact_lock(hashtext('iam.delegations'));
  IF NOT EXISTS (SELECT 1 FROM iam.user_roles WHERE user_id = NEW.from_user AND role_code = NEW.role_code) THEN
    RAISE EXCEPTION 'delegator does not hold role %', NEW.role_code USING ERRCODE = 'check_violation', CONSTRAINT = 'delegation_role';
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM iam.roles r JOIN iam.user_roles ur ON ur.user_id = NEW.to_user JOIN iam.roles d ON d.code = ur.role_code
    WHERE r.code = NEW.role_code AND d.function_line = r.function_line
      AND d.tier IN ('L1','L2','L3','L4') AND d.tier >= r.tier) THEN
    RAISE EXCEPTION 'delegate must hold an equal or higher tier in the same function line' USING ERRCODE = 'check_violation', CONSTRAINT = 'delegation_line';
  END IF;
  IF EXISTS (
    SELECT 1 FROM iam.delegations d
    WHERE d.id <> NEW.id AND d.revoked_at IS NULL AND d.role_code = NEW.role_code
      AND (d.to_user = NEW.from_user OR d.from_user = NEW.to_user)
      AND tstzrange(d.valid_from, d.valid_until) && tstzrange(NEW.valid_from, NEW.valid_until)) THEN
    RAISE EXCEPTION 'sub-delegation is not allowed' USING ERRCODE = 'check_violation', CONSTRAINT = 'delegation_chain';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER delegation_rules BEFORE INSERT OR UPDATE ON iam.delegations FOR EACH ROW EXECUTE FUNCTION iam.enforce_delegation();

-- FR-1.0: ล็อกมูลค่าสัญญาหลังอนุมัติ และ milestone ต้องรวมได้ 100%
CREATE FUNCTION project.lock_contract() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status = 'APPROVED_LOCKED' AND (NEW.status, NEW.original_value) IS DISTINCT FROM (OLD.status, OLD.original_value) THEN
    RAISE EXCEPTION 'contract is locked, use a variation order' USING ERRCODE = 'check_violation', CONSTRAINT = 'contract_locked';
  END IF;
  IF NEW.status IN ('PENDING_APPROVAL','APPROVED_LOCKED') AND NEW.status <> OLD.status
     AND (SELECT coalesce(sum(pct), 0) FROM project.payment_milestones WHERE contract_id = NEW.id) <> 100 THEN
    RAISE EXCEPTION 'milestones must total 100%%' USING ERRCODE = 'check_violation', CONSTRAINT = 'milestones_total';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER lock_contract BEFORE UPDATE ON project.client_contracts FOR EACH ROW EXECUTE FUNCTION project.lock_contract();

-- ---------------------------------------------------------------- Row-Level Security
CREATE FUNCTION iam.can_see_project(pid uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
  SELECT current_setting('app.all_projects', true) = 'on'
      OR pid = ANY (string_to_array(nullif(current_setting('app.project_ids', true), ''), ',')::uuid[])
$$;
COMMENT ON FUNCTION iam.can_see_project IS 'API ตั้ง app.all_projects / app.project_ids ต่อ transaction ถ้าไม่ตั้งจะไม่เห็นแถวใด';

-- ใช้ตอนล็อกอิน ก่อนที่จะรู้ขอบเขตโครงการ จึงต้องอ่านข้าม RLS ด้วยสิทธิ์เจ้าของฟังก์ชัน
CREATE FUNCTION iam.assigned_projects(uid uuid) RETURNS TABLE (project_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
  SELECT m.project_id FROM project.project_members m WHERE m.user_id = uid AND m.removed_at IS NULL
  UNION
  SELECT p.id FROM project.projects p WHERE uid IN (p.pm_id, p.senior_pm_id)
$$;
REVOKE EXECUTE ON FUNCTION iam.assigned_projects FROM PUBLIC;

DO $$
DECLARE t record;
BEGIN
  FOR t IN
    SELECT c.table_schema s, c.table_name n
    FROM information_schema.columns c JOIN information_schema.tables b USING (table_schema, table_name)
    WHERE c.column_name = 'project_id' AND b.table_type = 'BASE TABLE'
      AND c.table_schema IN ('project','cost','procurement','inventory','subcon','site','finance')
      AND c.table_name <> 'project_members'
  LOOP
    EXECUTE format('ALTER TABLE %I.%I ENABLE ROW LEVEL SECURITY', t.s, t.n);
    EXECUTE format('CREATE POLICY project_scope ON %I.%I USING (%s)', t.s, t.n,
      CASE WHEN t.n = 'warehouses' THEN 'project_id IS NULL OR iam.can_see_project(project_id)' ELSE 'iam.can_see_project(project_id)' END);
  END LOOP;
END $$;
ALTER TABLE project.projects ENABLE ROW LEVEL SECURITY;
CREATE POLICY project_scope ON project.projects USING (iam.can_see_project(id));

-- บทบาทฐานข้อมูลของ API และ worker ไม่ใช่เจ้าของตาราง จึงอยู่ใต้ RLS
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ecms_app') THEN
    CREATE ROLE ecms_app NOLOGIN;
  END IF;
END $$;
GRANT USAGE ON SCHEMA iam, core, project, cost, procurement, inventory, subcon, site, finance, integration TO ecms_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA iam, core, project, cost, procurement, inventory, subcon, site, finance, integration TO ecms_app;
GRANT EXECUTE ON FUNCTION iam.assigned_projects TO ecms_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA core, cost, inventory TO ecms_app;
REVOKE UPDATE, DELETE ON core.audit_log, cost.budget_ledger, inventory.stock_movements FROM ecms_app;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE t record;
BEGIN
  FOR t IN SELECT schemaname s, tablename n FROM pg_policies WHERE policyname = 'project_scope' LOOP
    EXECUTE format('DROP POLICY project_scope ON %I.%I', t.s, t.n);
    EXECUTE format('ALTER TABLE %I.%I DISABLE ROW LEVEL SECURITY', t.s, t.n);
  END LOOP;
END $$;
DROP TRIGGER lock_contract ON project.client_contracts;
DROP TRIGGER delegation_rules ON iam.delegations;
DROP TRIGGER sod10 ON iam.user_roles;
DROP TRIGGER sod00 ON core.approval_slots;
DROP TRIGGER append_only ON inventory.stock_movements;
DROP TRIGGER append_only ON cost.budget_ledger;
DROP TRIGGER append_only ON core.audit_log;
DROP TRIGGER audit_chain ON core.audit_log;
DROP FUNCTION iam.can_see_project, iam.assigned_projects, project.lock_contract, iam.enforce_delegation, iam.enforce_sod10, core.enforce_sod00,
  core.forbid_change, core.verify_audit_chain, core.audit_chain, core.audit_hash;
REVOKE ALL ON ALL TABLES IN SCHEMA iam, core, project, cost, procurement, inventory, subcon, site, finance, integration FROM ecms_app;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA core, cost, inventory FROM ecms_app;
REVOKE ALL ON SCHEMA iam, core, project, cost, procurement, inventory, subcon, site, finance, integration FROM ecms_app;
-- +goose StatementEnd

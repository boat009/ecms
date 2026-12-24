package reporting

func costStatus(params) []query {
	return []query{{Table{Columns: []Column{{"โครงการ", text, false}, {"WBS", text, false}, {"ชื่องาน", text, false}, {"Control Budget", money, true}, {"Committed", money, true}, {"Uninstalled", money, true},
		{"Actual", money, true}, {"คงเหลือ", money, true}, {"EAC", money, true}, {"งบเทียบ EAC", money, true}},
		Note: "EAC คือฉบับอนุมัติล่าสุดที่ไม่เกินงวดนี้ ช่องว่างคือยังไม่มี EAC ที่อนุมัติ"}, `
		SELECT j.code, w.code, w.name_th, x.control::text, x.committed::text, x.uninstalled::text, x.actual::text, (x.control - x.committed - x.uninstalled - x.actual)::text, e.eac::text, (x.control - e.eac)::text
		FROM p CROSS JOIN cost.project_budgets b JOIN project.projects j ON j.id = b.project_id JOIN project.wbs_codes w ON w.id = b.wbs_id
		CROSS JOIN LATERAL (
		  SELECT b.control_budget - coalesce(sum(l.delta_control), 0) AS control, b.committed - coalesce(sum(l.delta_committed), 0) AS committed,
		    b.uninstalled - coalesce(sum(l.delta_uninstalled), 0) AS uninstalled, b.actual - coalesce(sum(l.delta_actual), 0) AS actual
		  FROM cost.budget_ledger l WHERE l.project_id = b.project_id AND l.wbs_id = b.wbs_id AND l.posting_date >= p.until) x
		LEFT JOIN LATERAL (SELECT id FROM cost.eac_reviews r WHERE r.project_id = b.project_id AND r.status = 'APPROVED' AND r.period < p.until ORDER BY r.period DESC LIMIT 1) r ON true
		LEFT JOIN LATERAL (SELECT l.actual_to_date + l.estimate_to_complete AS eac FROM cost.eac_lines l WHERE l.eac_id = r.id AND l.wbs_id = b.wbs_id) e ON true
		WHERE p.project IS NULL OR b.project_id = p.project ORDER BY j.code, w.code`}}
}

func wip(params) []query {
	return []query{{Table{Columns: []Column{{"โครงการ", text, false}, {"ชื่อโครงการ", text, false}, {"มูลค่าสัญญา", money, true}, {"EAC", money, true}, {"ต้นทุนสะสม", money, true},
		{"POC จากต้นทุน (Cost-to-Cost)", pct, false}, {"ความคืบหน้าหน้างาน (Physical)", pct, false}, {"รายได้ที่รับรู้", money, true}, {"วางบิลสะสม", money, true},
		{"สินทรัพย์จากสัญญา", money, true}, {"หนี้สินจากสัญญา", money, true}, {"สำรองขาดทุน", money, true}},
		Note: "รายได้คำนวณจาก Cost-to-Cost เท่านั้น ความคืบหน้าหน้างานมาจากรายงานประจำวันที่อนุมัติแล้ว ใช้เปรียบเทียบและไม่เข้าบัญชี โครงการที่ช่องว่างคือยังไม่ได้รับรู้รายได้ของงวดนี้"}, `
		SELECT j.code, j.name, r.contract_value::text, r.eac_amount::text, r.poc_cost::text, round(r.poc_pct, 2)::text, x.physical::text, r.cumulative_revenue::text, r.cumulative_billing::text,
		  greatest(r.contract_balance, 0)::text, greatest(-r.contract_balance, 0)::text,
		  CASE WHEN r.id IS NOT NULL THEN coalesce((SELECT sum(o.adjustment) FROM finance.onerous_provisions o JOIN finance.revenue_recognitions e ON e.id = o.recognition_id WHERE o.project_id = j.id AND o.status = 'APPROVED' AND e.period < p.until), 0) END::text
		FROM p CROSS JOIN project.projects j LEFT JOIN finance.revenue_recognitions r ON r.project_id = j.id AND r.period = p.start
		CROSS JOIN LATERAL (
		  SELECT round(sum(t.weight_pct * coalesce((SELECT e.new_pct FROM project.progress_entries e JOIN project.daily_reports d ON d.id = e.report_id
		    WHERE e.task_id = t.task_id AND d.status = 'APPROVED' AND d.report_date < p.until ORDER BY d.report_date DESC, d.approved_at DESC LIMIT 1), 0)) / 100, 2) AS physical
		  FROM project.schedule_baselines b JOIN project.baseline_tasks t ON t.baseline_id = b.id WHERE b.project_id = j.id AND b.status = 'ACTIVE') x
		WHERE (p.project IS NULL OR j.id = p.project) AND (r.id IS NOT NULL OR j.status IN ('ACTIVE','ON_HOLD') AND coalesce(j.start_date, j.created_at::date) < p.until) ORDER BY j.code`}}
}

func inTransit(params) []query {
	return []query{{Table{Columns: []Column{{"ใบโอน", text, false}, {"ต้นทาง", text, false}, {"ปลายทาง", text, false}, {"รหัสสินค้า", text, false}, {"สินค้า", text, false}, {"จำนวน", qty, false}, {"หน่วย", text, false},
		{"มูลค่า", money, true}, {"วันที่ออกจากต้นทาง", date, false}, {"วันระหว่างทาง", qty, false}}, Note: "มูลค่ารวมค่าขนส่ง ของขาดที่ยังไม่ตัดจ่ายยังอยู่ในรายงานนี้"}, `
		SELECT t.doc_no, f.name, d.name, i.code, i.name || ' ' || i.spec, x.qty::text, i.unit, x.value::text, x.shipped::text, (p.until - 1 - x.shipped)::text
		FROM p CROSS JOIN LATERAL (
		  SELECT coalesce(l.sto_id, m.source_id) AS sto, m.item_id, sum(m.qty) AS qty, sum(m.value) AS value, min(m.document_date) AS shipped
		  FROM inventory.stock_movements m JOIN inventory.warehouses w ON w.id = m.warehouse_id AND w.kind = 'IN_TRANSIT'
		  LEFT JOIN inventory.transfer_discrepancies z ON z.adjustment_id = m.source_id AND m.movement_type = 'WRITE_OFF' LEFT JOIN inventory.sto_lines l ON l.id = z.sto_line_id
		  WHERE m.posting_date < p.until GROUP BY 1, 2 HAVING sum(m.qty) <> 0 OR sum(m.value) <> 0) x
		JOIN inventory.stock_transfer_orders t ON t.id = x.sto JOIN inventory.items i ON i.id = x.item_id
		LEFT JOIN inventory.warehouses f ON f.id = t.from_warehouse LEFT JOIN inventory.warehouses d ON d.id = t.to_warehouse
		WHERE (iam.can_see_project(f.project_id) OR iam.can_see_project(d.project_id)) AND (p.project IS NULL OR p.project IN (f.project_id, d.project_id)) ORDER BY x.shipped, t.doc_no, i.code`}}
}

func inventoryAging(params) []query {
	return []query{{Table{Columns: []Column{{"คลัง", text, false}, {"รหัสสินค้า", text, false}, {"สินค้า", text, false}, {"จำนวน", qty, false}, {"หน่วย", text, false}, {"0-90 วัน", money, true}, {"91-180 วัน", money, true},
		{"181-365 วัน", money, true}, {"เกิน 365 วัน", money, true}, {"มูลค่ารวม", money, true}, {"ค่าเผื่อ", money, true}, {"มูลค่าสุทธิ", money, true}},
		Note: "อายุนับจากวันที่รับเข้า โดยถือว่าของที่เหลือคือของที่รับเข้าล่าสุด"}, `
		, stock AS (
		  SELECT m.warehouse_id, m.item_id, sum(m.qty) AS qty, sum(m.value) AS value FROM p CROSS JOIN inventory.stock_movements m WHERE m.posting_date < p.until GROUP BY 1, 2 HAVING sum(m.qty) > 0),
		layers AS (
		  SELECT s.warehouse_id, s.item_id, p.until - 1 - m.document_date AS age, greatest(least(m.qty, s.qty - coalesce(sum(m.qty) OVER (PARTITION BY s.warehouse_id, s.item_id ORDER BY m.document_date DESC, m.id DESC
		    ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0)), 0) * s.value / s.qty AS value
		  FROM p CROSS JOIN stock s JOIN inventory.stock_movements m ON m.warehouse_id = s.warehouse_id AND m.item_id = s.item_id AND m.qty > 0 AND m.posting_date < p.until),
		aged AS (
		  SELECT warehouse_id, item_id, round(coalesce(sum(value) FILTER (WHERE age BETWEEN 91 AND 180), 0), 2) AS b, round(coalesce(sum(value) FILTER (WHERE age BETWEEN 181 AND 365), 0), 2) AS c,
		    round(coalesce(sum(value) FILTER (WHERE age > 365), 0), 2) AS d FROM layers GROUP BY 1, 2)
		SELECT w.name, i.code, i.name || ' ' || i.spec, s.qty::text, i.unit, (s.value - a.b - a.c - a.d)::text, a.b::text, a.c::text, a.d::text, s.value::text, y.allowance::text, (s.value - y.allowance)::text
		FROM p CROSS JOIN stock s JOIN aged a USING (warehouse_id, item_id) JOIN inventory.warehouses w ON w.id = s.warehouse_id AND w.kind <> 'IN_TRANSIT' JOIN inventory.items i ON i.id = s.item_id
		CROSS JOIN LATERAL (SELECT coalesce(sum(CASE z.kind WHEN 'WRITE_DOWN' THEN z.amount ELSE -z.amount END), 0) AS allowance FROM inventory.stock_adjustments z
		  WHERE z.warehouse_id = s.warehouse_id AND z.item_id = s.item_id AND z.kind IN ('WRITE_DOWN','WRITE_DOWN_REVERSAL') AND z.status = 'APPROVED' AND z.posting_date < p.until) y
		WHERE p.project IS NULL OR w.project_id = p.project ORDER BY w.kind, w.name, a.d DESC, a.c DESC, i.code`}}
}

func equipment(p params) []query {
	// วันที่ใช้งานนับถึงวันนี้เมื่อดูงวดปัจจุบัน
	const used = `greatest(least(coalesce(h.returned_on, p.until), p.until, (now() AT TIME ZONE 'Asia/Bangkok')::date + 1) - greatest(h.on_site_from, p.start), 0)`
	list := []query{{Table{Title: "อุปกรณ์ในแต่ละโครงการ", Columns: []Column{{"โครงการ", text, false}, {"WBS", text, false}, {"รหัส", text, false}, {"อุปกรณ์", text, false}, {"จำนวน", qty, false}, {"หน่วย", text, false},
		{"เข้าไซต์", date, false}, {"คืนแล้วเมื่อ", date, false}, {"วันใช้งานในงวด", qty, false}, {"ค่าเช่าในงวด", money, true}, {"มูลค่าตามบัญชี", money, true}}}, `
		SELECT j.code, w.code, i.code, i.name || ' ' || i.spec, h.qty::text, i.unit, h.on_site_from::text, CASE WHEN h.returned_on < p.until THEN h.returned_on END::text, ` + used + `::text,
		  coalesce((SELECT sum(l.delta_actual) FROM inventory.equipment_charges c JOIN cost.budget_ledger l ON l.source_id = c.id AND l.event = 'RENTAL' WHERE c.holding_id = h.id AND l.posting_date >= p.start AND l.posting_date < p.until), 0)::text,
		  CASE WHEN h.returned_on IS NULL OR h.returned_on >= p.until THEN h.book_value ELSE 0 END::text
		FROM p CROSS JOIN inventory.equipment_holdings h JOIN project.projects j ON j.id = h.project_id JOIN project.wbs_codes w ON w.id = h.wbs_id JOIN inventory.items i ON i.id = h.item_id
		WHERE h.on_site_from < p.until AND (h.returned_on IS NULL OR h.returned_on >= p.start) AND (p.project IS NULL OR h.project_id = p.project) ORDER BY j.code, i.code, h.on_site_from`}}
	if !p.All || p.Project != nil { // ผู้ที่เห็นบางโครงการไม่มีข้อมูลพอคำนวณอัตราการใช้ทั้งบริษัท
		return list
	}
	return append([]query{{Table{Title: "อัตราการใช้รวมทั้งบริษัท", Columns: []Column{{"รหัส", text, false}, {"อุปกรณ์", text, false}, {"หน่วย", text, false}, {"คลัง HQ", qty, false}, {"ระหว่างทาง", qty, false}, {"ที่ไซต์", qty, false},
		{"ทั้งหมด", qty, false}, {"อัตราการใช้", pct, false}}, Note: "อัตราการใช้คือจำนวนคูณวันที่อยู่ไซต์ หารด้วยจำนวนทั้งหมด ณ สิ้นงวดคูณจำนวนวันในงวด"}, `
		SELECT i.code, i.name || ' ' || i.spec, i.unit, x.hq::text, x.transit::text, y.site::text, z.total::text, CASE WHEN z.total > 0 THEN round(least(y.days * 100 / (z.total * d.days), 100), 2) END::text
		FROM p CROSS JOIN LATERAL (SELECT greatest(least(p.until, (now() AT TIME ZONE 'Asia/Bangkok')::date + 1) - p.start, 1) AS days) d CROSS JOIN inventory.items i
		CROSS JOIN LATERAL (SELECT coalesce(sum(m.qty) FILTER (WHERE w.kind = 'HQ'), 0) AS hq, coalesce(sum(m.qty) FILTER (WHERE w.kind = 'IN_TRANSIT'), 0) AS transit
		  FROM inventory.stock_movements m JOIN inventory.warehouses w ON w.id = m.warehouse_id WHERE m.item_id = i.id AND m.posting_date < p.until) x
		CROSS JOIN LATERAL (SELECT coalesce(sum(h.qty) FILTER (WHERE h.returned_on IS NULL OR h.returned_on >= p.until), 0) AS site, coalesce(sum(h.qty * ` + used + `), 0) AS days
		  FROM inventory.equipment_holdings h WHERE h.item_id = i.id AND h.on_site_from < p.until) y
		CROSS JOIN LATERAL (SELECT x.hq + x.transit + y.site AS total) z
		WHERE i.item_type = 'REUSABLE' AND (z.total > 0 OR y.days > 0) ORDER BY i.code`}}, list...)
}

func trialBalance(params) []query {
	return []query{
		{Table{Title: "งบทดลอง", Columns: []Column{{"รหัสบัญชี", text, false}, {"บัญชี", text, false}, {"ยกมา", money, true}, {"เดบิตในงวด", money, true}, {"เครดิตในงวด", money, true}, {"ยอดเดบิต", money, true}, {"ยอดเครดิต", money, true}},
			Note: "มาจากใบสำคัญบัญชีของ ECMS เท่านั้น ไม่รวมยอดยกมาและรายการที่บันทึกใน ERP โดยตรง รหัสว่างคือยังไม่ได้กำหนดในผังบัญชี"}, `
		SELECT x.code, x.name, x.opening::text, x.debit::text, x.credit::text, greatest(x.opening + x.debit - x.credit, 0)::text, greatest(x.credit - x.opening - x.debit, 0)::text
		FROM (SELECT coalesce(l.account_code, m.account_code) AS code, m.description AS name, coalesce(sum(l.debit - l.credit) FILTER (WHERE j.posting_date < p.start), 0) AS opening,
		    coalesce(sum(l.debit) FILTER (WHERE j.posting_date >= p.start), 0) AS debit, coalesce(sum(l.credit) FILTER (WHERE j.posting_date >= p.start), 0) AS credit
		  FROM p CROSS JOIN finance.journal_vouchers j JOIN finance.jv_lines l ON l.jv_id = j.id JOIN finance.coa_mappings m ON m.event = l.event AND m.leg = l.leg WHERE j.posting_date < p.until GROUP BY 1, 2) x
		ORDER BY x.code NULLS LAST, x.name`},
		// ชื่อบัญชีในผังบัญชีเป็นค่าคงที่จาก migration จึงใช้จับคู่กับทะเบียนย่อยได้
		{Table{Title: "กระทบยอดกับทะเบียนย่อย", Columns: []Column{{"รายการ", text, false}, {"ทะเบียนย่อย", money, false}, {"ใบสำคัญบัญชี", money, false}, {"ผลต่าง", money, false}},
			Note: "ผลต่างเกิดเมื่อมีเอกสารที่ยังไม่ถึงรอบสร้างใบสำคัญบัญชี ปกติสร้างทุกวันเวลา 23:00 น. และตอนปิดงวด"}, `
		, gl AS (SELECT m.description AS name, l.event, l.leg, sum(l.debit - l.credit) AS amount FROM p CROSS JOIN finance.journal_vouchers j JOIN finance.jv_lines l ON l.jv_id = j.id
		  JOIN finance.coa_mappings m ON m.event = l.event AND m.leg = l.leg WHERE j.posting_date < p.until GROUP BY 1, 2, 3),
		stock AS (SELECT w.kind, sum(m.value) AS value FROM p CROSS JOIN inventory.stock_movements m JOIN inventory.warehouses w ON w.id = m.warehouse_id
		  WHERE m.posting_date < p.until AND m.movement_type NOT IN ('OPENING','COUNT_GAIN') GROUP BY 1)
		SELECT x.name, x.book::text, x.gl::text, (x.book - x.gl)::text FROM p CROSS JOIN LATERAL (VALUES
		  (1, 'วัสดุคงคลัง HQ', coalesce((SELECT value FROM stock WHERE kind = 'HQ'), 0), coalesce((SELECT sum(amount) FROM gl WHERE name = 'วัสดุคงคลัง HQ'), 0)),
		  (2, 'วัสดุหน้างาน (Uninstalled)', coalesce((SELECT value FROM stock WHERE kind = 'SITE'), 0), coalesce((SELECT sum(amount) FROM gl WHERE name = 'วัสดุหน้างาน (Uninstalled)'), 0)),
		  (3, 'ของระหว่างทาง', coalesce((SELECT value FROM stock WHERE kind = 'IN_TRANSIT'), 0), coalesce((SELECT sum(amount) FROM gl WHERE name = 'ของระหว่างทาง'), 0)),
		  (4, 'ต้นทุนจริงของโครงการ (Actual)', coalesce((SELECT sum(delta_actual) FROM cost.budget_ledger WHERE posting_date < p.until AND source_type <> 'OPENING_BALANCE'), 0),
		    coalesce((SELECT sum(amount) FROM gl WHERE leg = 'DEBIT' AND event IN ('MATERIAL_ISSUE','WRITE_OFF_SITE','EQUIPMENT_LOST','EQUIPMENT_DAMAGED','EQUIPMENT_RENT','LABOR','REWORK','SUBCON_COST','PETTY_CASH_EXPENSE')), 0)),
		  (5, 'ลูกหนี้การค้า', coalesce((SELECT sum(gross_amount - advance_deduct - retention_deduct + vat_amount) FROM finance.ar_billings WHERE posting_date < p.until), 0)
		    - coalesce((SELECT sum(amount + wht_amount) FROM finance.ar_receipts WHERE voided_at IS NULL AND posting_date < p.until), 0), coalesce((SELECT sum(amount) FROM gl WHERE name = 'ลูกหนี้การค้า'), 0)),
		  (6, 'รายได้ค่าก่อสร้างสะสม', coalesce((SELECT sum(r.cumulative_revenue - coalesce(o.revenue, 0)) FROM (SELECT DISTINCT ON (project_id) project_id, cumulative_revenue FROM finance.revenue_recognitions WHERE period < p.until ORDER BY project_id, period DESC) r
		    LEFT JOIN (SELECT b.project_id, round(b.previous_poc_pct * c.original_value / 100, 2) AS revenue FROM finance.opening_balances b JOIN project.client_contracts c ON c.project_id = b.project_id WHERE b.status = 'LOCKED') o USING (project_id)), 0),
		    -coalesce((SELECT sum(amount) FROM gl WHERE name = 'รายได้ค่าก่อสร้าง'), 0))) AS x(seq, name, book, gl) ORDER BY x.seq`},
	}
}

func mdDocuments(params) []query {
	return []query{{Table{Columns: []Column{{"เลขที่", text, false}, {"เรื่อง", text, false}, {"โครงการ", text, false}, {"ผู้จัดทำ", text, false}, {"มูลค่า", money, true}, {"วันที่ส่ง", date, false}, {"สถานะ", text, false}, {"ผู้อนุมัติ", text, false}},
		Note: "รวมเอกสารที่ส่งอนุมัติในไตรมาสของเดือนที่เลือก MD อนุมัติเอกสารของตนเองไม่ได้ ผู้อนุมัติจึงต้องเป็นคนอื่นทุกใบ"}, `
		SELECT r.doc_no, r.title, j.code, u.display_name, r.amount::text, (r.submitted_at AT TIME ZONE 'Asia/Bangkok')::date::text,
		  CASE r.status WHEN 'PENDING' THEN 'รออนุมัติ' WHEN 'APPROVED' THEN 'อนุมัติแล้ว' WHEN 'REJECTED' THEN 'ไม่อนุมัติ' WHEN 'RETURNED' THEN 'ส่งกลับแก้ไข' ELSE r.status END,
		  (SELECT string_agg(a.display_name, ', ' ORDER BY s.step_no) FROM core.approval_slots s JOIN iam.users a ON a.id = s.decided_by WHERE s.request_id = r.id AND s.status = 'APPROVED')
		FROM p CROSS JOIN core.approval_requests r JOIN iam.users u ON u.id = r.created_by LEFT JOIN project.projects j ON j.id = r.project_id
		WHERE EXISTS (SELECT 1 FROM iam.user_roles x WHERE x.user_id = r.created_by AND x.role_code = 'MD')
		  AND r.submitted_at >= date_trunc('quarter', p.start::timestamp) AT TIME ZONE 'Asia/Bangkok' AND r.submitted_at < (date_trunc('quarter', p.start::timestamp) + interval '3 months') AT TIME ZONE 'Asia/Bangkok'
		ORDER BY r.submitted_at`}}
}

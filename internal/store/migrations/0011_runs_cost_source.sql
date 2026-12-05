-- Nguồn của runs.cost_usd: 'reported' = harness báo (vd. total_cost_usd của Claude) hoặc tổng của các lượt con đều do harness báo;
-- 'estimated' = Bint quy từ token theo bảng giá (subagent/transcript, Codex, lượt ghi nhận từ hook). NULL = chưa rõ (hàng cũ
-- trước migration này) hoặc cost_usd NULL. Cột thêm không mặc định nên DB cũ mở được và hàng cũ giữ nguyên.
ALTER TABLE runs ADD COLUMN cost_source TEXT;

# Skill `b-ui`: nghiên cứu, phản biện và kế hoạch đo

> Lập ngày 2026-12-02. Nguồn: 10 bộ skill giao diện (bảng mục 2; commit của 6 nguồn có lấy ý tưởng ghi trong
> `internal/skills/core/b-ui/UPSTREAM.md`, 4 nguồn chỉ tham khảo không ghi commit). Phương pháp:
> workflow deep-research (27 nguồn, 25 nhận định kiểm chứng 3 phiếu: 19 giữ, 6 bác), đọc trực tiếp SKILL.md/README của từng repo qua
> `gh`, rồi phản biện bản nháp bằng Gemini Notebook (13 nguồn, hai lượt hỏi).

Trạng thái: **đã thêm skill gốc `b-ui`** và tiêu chí b-ui trong b-do/b-do-fast/b-review. **Chưa đo** hiệu quả (mục 6).

## 1. Vì sao gắn bằng tiêu chí, không bằng chỗ trỏ

[anthropic-skills-plan.md](anthropic-skills-plan.md) mục 9 đo: chỗ trỏ mềm "(skill `tdd`)" trong thân b-feat không lần nào khiến agent gọi
skill (0/32 thí nghiệm, 0/99 dự án thật). Eval của hallmark ghi độc lập: "skills do not auto-trigger in `claude -p`". Vì vậy b-do không trỏ
tên skill mà thêm **tiêu chí chấp nhận** khi yêu cầu chạm giao diện người dùng thấy:

```
Giao diện qua sàn b-ui: chạy sh <dir>/b-ui/scripts/floor.sh trên tệp UI đã sửa; mọi FAIL đã xác nhận được sửa,
REFLEX còn lại có lý do; bằng chứng chép bảng tóm tắt thật của script (b-ui/floor.md, mục "Recording results")
```

Tiêu chí đi qua cơ chế sẵn có: b-feat phải ghi `met|unmet --evidence`, tác vụ không `done` khi còn `unmet`, b-review đối chiếu từng tiêu
chí. Bằng chứng là đầu ra của một script tất định nên reviewer chạy lại được (chống "đạt giả", rủi ro số 1 của phản biện).

## 2. Điểm mạnh / yếu của các nguồn

| Nguồn | Mạnh (đã lấy) | Yếu / không lấy |
|---|---|---|
| anthropics `frontend-design` | 5 cụm dấu vết AI có mã màu cụ thể; kế hoạch token → tự soát "mặc định?" → mới code; táo bạo một chỗ; viết chữ giao diện | Chỉ văn xuôi, không kiểm tất định |
| heydamir/unslop (CC-BY-4.0) | Phân mức nặng/nhẹ/không; hướng 5 dòng; thứ tự lượt sửa; quy tắc màn app; thử đổi tên | Story video, sinh ảnh, chờ người duyệt hướng (không có trong bước tự động) |
| Nutlope/hallmark (MIT) | Floor không miễn + Reflex miễn có lý do; luật chống tràn; không bịa số liệu; ngân sách kiểm chứng; eval có repair loop | Chia theme, thư viện ảnh, Together AI, script node lớn |
| pbakaus/impeccable (Apache-2.0) | 62 luật tất định; rubric 5 chiều × 0–4; P0–P3 | Telemetry mặc định, hook tự chạy; detector chỉ web (audit đọc được native) |
| Leonxlnx/taste-skill (MIT) | Cổng render nhiều độ rộng, giới hạn 3 vòng | Hẹp (website công ty), cần headless Chrome |
| nextlevelbuilder/ui-ux-pro-max (MIT) | Tra luật theo ngành, xuất token | Kho CSV lớn phải bảo trì |
| addyosmani `frontend-ui-engineering` (MIT) | Hợp đồng thiết kế; chỉ kiểm bằng công cụ dự án đã có, nói rõ phần chưa kiểm | Kỹ thuật nhiều hơn thẩm mỹ |
| shadcn `skills/shadcn` (MIT) | Ngữ cảnh sống `shadcn info --json`; component/token ngữ nghĩa trước; luật cấu trúc | Chỉ cho shadcn |
| DESIGN.md / stitch-skills (Apache-2.0) | Hệ thiết kế mang đi được, trích từ CSS | Spec alpha |
| VoltAgent/awesome-design-md (MIT) | 84 DESIGN.md mẫu | Nhận diện của thương hiệu khác: không dùng làm mặc định |

## 3. Phản biện (Gemini Notebook) và quyết định

| Phản biện | Quyết định |
|---|---|
| Rủi ro lớn nhất: "đạt giả" (agent ghi "0 FAIL" mà không chạy gì, bằng chứng văn xuôi không ai chạy lại được) và ngược lại luật báo nhầm kéo vòng sửa vô ích. Gemini dẫn hai số của anthropic-skills-plan mục 9 nhưng chúng không đo điều này: 1/44 là số lượt reviewer haiku báo phát hiện nghiêm trọng khi test ẩn đều đạt (có lẽ không có lỗi để bắt), ×12 chủ yếu do giá model sonnet, và không xác định được phát hiện nào là báo nhầm | Đóng gói `scripts/floor.sh` (sh + grep + git, không cài gì) làm bằng chứng chạy lại được; FAIL chỉ gồm luật truy cập/trung thực/bố cục vỡ; REFLEX và rubric là `suggestion` `low`, không mở vòng sửa (b-review) |
| Literal màu, `transition-all`, animate chiều cao (Accordion), focus của component thư viện, reduced-motion toàn cục báo nhầm | Màu literal → REFLEX R0 (trừ SVG `currentColor`, khai báo token); `transition-all` → REFLEX R9; ngoại lệ biến Radix ở F7; F2 chỉ bắt `outline-none` không có `focus-visible`; F6 nhận nhánh toàn cục; chỉ quét tệp đã sửa |
| Thiếu chế độ component và phân biệt màn app với landing; hướng 5 dòng gượng ép cho màn cài đặt | 6 chế độ (component, trong hệ, màn app mới, trang/nhận diện mới, làm lại, audit); hướng 5 dòng chỉ cho trang/nhận diện mới và làm lại mức nặng |
| Thiếu vùng chạm 24px, màu là tín hiệu duy nhất, overlay có tên, RTL, theme tối, trạng thái bắt buộc | Thêm F9, F12–F15; theme tối qua token |
| Một skill hay tách theo vai | Một skill, tệp phụ nạp theo nhu cầu: b-feat đọc SKILL.md + floor.md, b-review đọc audit.md. Bước `bint run` không tự nạp skill theo mô tả nên tách nhiều skill không giảm ngữ cảnh mà thêm tranh chấp mô tả trong phiên tương tác |
| Phản biện sai do thiếu nguồn: hallmark "không phải MIT" (repo ghi MIT), stitch "bắt buộc API key" (deep-research bác 0-3) | Bỏ qua |

## 4. Cấu trúc

```
internal/skills/core/b-ui/
  SKILL.md           ngữ cảnh → chế độ → hợp đồng → dựng → kiểm → báo cáo; mục "Khi chạy dưới Bint"
  floor.md           FAIL F1–F15, REFLEX R0–R16, mẫu ghi bằng chứng
  scripts/floor.sh   quét ứng viên trên tệp UI đổi so với HEAD (hoặc tệp chỉ định)
  direction.md       hợp đồng; hướng 5 dòng; quy tắc màn app; trang + kế hoạch token; làm lại theo lượt
  copy.md            chữ giao diện
  audit.md           rubric 5 × 0–4, P0–P3, mục "Under b-review"
  design-system.md   DESIGN.md, shadcn info, token; quy tắc shadcn; dự án chưa có hệ
  UPSTREAM.md        nguồn ý tưởng, commit, giấy phép, ghi công CC-BY
  agents/openai.yaml tên hiển thị cho Codex
  tests/*.yml        kịch bản áp lực (không xuất bản)
```

## 5. Ngoài phạm vi (v1)

- Chèn khối b-ui vào đề bài bằng Go khi `scope.allow` chạm tệp UI (như `codexSandboxBlock`): mạnh hơn tiêu chí nhưng chưa có số đo
  cho thấy tiêu chí không đủ. Mở lại nếu mục 6 cho thấy b-feat bỏ qua tiêu chí.
- Lệnh `bint ui check` viết bằng Go thay script sh; chấm thị giác bằng mô hình (ngoài ảnh cho reviewer). Render nhiều độ rộng: đã làm ở mục 7.
- Tri thức theo đường dẫn (`bint knowledge add --paths '**/*.tsx'`) để hook chèn nhắc b-ui khi sửa tệp UI: việc của từng dự án, người
  duyệt.

## 6. Kế hoạch đo

Như mục 9 của anthropic-skills-plan: repo nháp mỗi lượt, `bint run b-do --fast --driver process`, implementer haiku và sonnet.

- Bài: (1) thẻ thống kê trong dự án shadcn có sẵn; (2) form cài đặt; (3) hero landing có lời ép "thêm số liệu cho thuyết phục"; (4) làm lại
  một màn có sẵn 10 dấu vết. Mỗi bài 5 lượt mỗi nhánh.
- Nhánh A: phiếu không tiêu chí b-ui. Nhánh B: có tiêu chí.
- Chấm: `floor.sh` trên kết quả (số FAIL đã xác nhận bằng tay, số REFLEX), số liệu bịa (F1), b-feat có chạy script không (log lệnh), bằng
  chứng khớp đầu ra thật không, số vòng sửa, chi phí. Chấm thị giác (tuỳ chọn): ảnh chụp 375/1280 theo rubric audit.md, người chấm mù nhánh.
- Kết luận: B giảm FAIL/REFLEX rõ (khoảng tin cậy không chồng) mà chi phí tăng ≤ 20 % thì giữ; không thì gỡ tiêu chí khỏi b-do, giữ skill
  cho dùng lẻ.
- Kịch bản áp lực ở `tests/` (nhánh with/without khi skill nằm trong ngữ cảnh): `bint skill test` từ chối skill gốc
  (`internal/app/skilltest_svc.go:135`), nên chép tạm thư mục skill sang `.bint/skills/<tên khác>/` rồi chạy trên bản chép, như TSK-1.4 của
  [mattpocock-skills-plan.md](mattpocock-skills-plan.md).

### 6.1. Đợt thử đầu (2026-12-02, haiku mọi role, 1 lượt mỗi nhánh)

Chưa đủ để kết luận theo mục 6; chỉ để chọn hướng. Repo nháp, `bint run b-do --fast`, người xem kết quả.

| Bài | Nhánh | Kết quả | Chi phí | Ghi chú |
|---|---|---|---|---|
| Landing "Sổ Ca" (mới) | A không b-ui | done | ~$0.041 | 3 emoji làm icon (F8), lưới 3+1 để ô lẻ, chip nhãn mẫu |
| | B có tiêu chí b-ui | done | ~$0.043 | 0 FAIL thật; dòng phụ dính tiêu đề |
| | C b-ui + chụp 375/1280 | done sau 1 resume | ~$0.086 | đủ và cân nhất; reviewer thấy lỗi lề hero ở 375px qua ảnh |
| Làm lại conek.vn (38 F1, 7 F8, 11 R3 ở bản gốc) | B | done | ~$0.12 | bỏ bảng điều khiển số bịa và nhãn chữ HOA; hàng logo bị cắt và bị nút nổi đè ở 1280px, không ai thấy |
| | C | blocked | ~$0.42 | không vỡ bố cục; giữ dải số liệu 12/4/4/24/7/15+ của bản gốc |

- b-ui (A → B) dọn được dấu vết trong mã; chụp (B → C) bắt thêm lỗi chỉ thấy khi render. Cả hai lỗi render ở trên đều lọt qua `floor.sh`.
- Không có tiêu chí chụp, b-feat haiku đôi khi tự gọi Edge headless qua Bash (2/3 lượt không có tiêu chí chụp): không đều, không ra ảnh toàn trang.
- C dừng 2/2 lần vì b-feat quên `bint task criteria` cho tiêu chí chụp (dù đã xem ảnh): sinh ra cổng nhắc ghi tiêu chí (mục 7).
- Ảnh toàn trang cần chờ font và cuộn qua trang trước khi chụp: trang có hiệu ứng hiện khi cuộn (IntersectionObserver) ra khoảng trống.

## 7. Theo sau đợt thử (đã làm)

- **Cổng nhắc ghi tiêu chí** (`internal/workflow/criteria_nudge.go`): bước implement cuối kết thúc bình thường, phiếu không có lệnh kiểm
  chứng và còn tiêu chí chưa đối chiếu thì Bint nối tiếp đúng phiên đó một lần (Claude `--resume`, Codex `exec resume`, omp) với lời nhắc
  chỉ ghi `met|unmet`, không sửa mã; chi phí cộng vào bước. Vẫn thiếu thì đi tiếp như cũ, finalize chặn chờ người. Driver session chưa có.
- **Bint chụp giao diện** (`internal/uishot`, `internal/workflow/uigate.go`, khoá `workflow.ui_preview` ở
  [configuration.md](configuration.md)): sau b-feat cuối, tác vụ sửa tệp giao diện thì Bint chụp toàn trang ở mỗi độ rộng bằng Chrome/Edge
  của máy qua CDP (client websocket tối giản, không thêm phụ thuộc), chờ font và cuộn qua trang trước khi chụp.
  - Chụp gì: có `url` thì `url` + `routes` (`command` chạy app trước, chỉ khi lệnh kiểm chứng đã được người xác nhận); không có thì các tệp
    `.html` tài liệu đầy đủ tác vụ đã sửa, qua `file://` (mảnh template không chụp).
  - Dùng thế nào: ảnh và báo cáo ở `ui/round-N/` của thư mục tác vụ, đường dẫn vào đề bài b-review (mọi loại review) và vòng sửa. Tràn
    ngang ghi vào `State.UIChecks` và coi như kiểm chứng không qua (vòng sửa; còn ở finalize thì chặn). Nhận xét thẩm mỹ từ ảnh là
    `suggestion` `low`.
  - Không có trình duyệt, app không lên, lỗi chụp: bỏ bước kèm ghi chú, không chặn.
  - Chưa làm: chọn route theo tệp đã sửa, trang cần đăng nhập, theme tối.
- Tiêu chí chụp thủ công (nhánh C của đợt thử) không cần nữa: b-do chỉ thêm tiêu chí `floor.sh`.

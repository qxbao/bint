#!/bin/sh
# floor.sh — quét sàn b-ui trên tệp giao diện, in ứng viên theo từng luật (floor.md).
#
#   sh floor.sh [tệp…]     không có tệp: tệp UI đổi so với HEAD, kể cả tệp mới chưa theo dõi
#
# Kết quả là ỨNG VIÊN, không phải phán quyết: mở từng dòng, xác nhận trong ngữ cảnh. Chỉ dùng sh, grep, git (không cài gì).
# Mã thoát: 0 khi chạy xong (kể cả có ứng viên), 2 khi không có tệp nào để quét.

UI_RE='\.(tsx|jsx|vue|svelte|astro|html|htm|css|scss|sass|less|mdx)$'

if [ "$#" -gt 0 ]; then
	files=$(printf '%s\n' "$@")
else
	files=$( { git diff --name-only HEAD 2>/dev/null; git ls-files --others --exclude-standard 2>/dev/null; } | sort -u)
fi
files=$(printf '%s\n' "$files" | grep -E "$UI_RE" | while IFS= read -r f; do [ -f "$f" ] && printf '%s\n' "$f"; done)
if [ -z "$files" ]; then
	echo "b-ui floor: không có tệp giao diện nào để quét (đuôi: tsx jsx vue svelte astro html css scss less mdx)" >&2
	exit 2
fi
n_files=$(printf '%s\n' "$files" | wc -l | tr -d ' ')

has_pcre=1
grep -P '' /dev/null >/dev/null 2>&1
[ "$?" -eq 2 ] && has_pcre=0

summary=""

# scan <mã> <mô tả> <E|P|B> <mẫu> [mẫu loại trừ]: in dòng trúng của mọi tệp, cộng vào tóm tắt. B = ERE trên byte (LC_ALL=C) cho
# mẫu dựng từ byte UTF-8: không phụ thuộc locale (grep -P với \x{…} chỉ khớp ký tự khi locale là UTF-8).
scan() {
	id=$1 desc=$2 mode=$3 pat=$4 excl=$5
	if [ "$mode" = P ] && [ "$has_pcre" -eq 0 ]; then
		summary="$summary$id	chưa kiểm (grep không hỗ trợ -P)	$desc
"
		return
	fi
	out=$(printf '%s\n' "$files" | while IFS= read -r f; do
		if [ "$mode" = B ]; then LC_ALL=C grep -nH -E -- "$pat" "$f"; else grep -nH -"$mode" -- "$pat" "$f"; fi 2>/dev/null
	done)
	if [ -n "$excl" ] && [ -n "$out" ]; then
		out=$(printf '%s\n' "$out" | grep -vE -- "$excl")
	fi
	if [ -n "$out" ]; then
		c=$(printf '%s\n' "$out" | wc -l | tr -d ' ')
		printf '== %s %s (%s)\n%s\n\n' "$id" "$desc" "$c" "$out"
	else
		c=0
	fi
	summary="$summary$id	$c	$desc
"
}

echo "b-ui floor: quét $n_files tệp"
printf '%s\n' "$files" | sed 's/^/  /'
echo

# FAIL — ứng viên phải xác nhận rồi sửa
# F1 bỏ dòng có phần trăm là giá trị CSS/style (`width: 100%;`, `translate(-50%, -50%)`, `w-[50%]`): báo nhầm thường gặp nhất.
scan F1 "số liệu/lời chứng cần nguồn" E '[0-9][0-9,.]*[[:space:]]*(\+|%|k\+|x faster|users|customers|teams|reviews|người dùng|khách hàng)' ':[[:space:]]*[^;:]*[0-9]%[[:space:]]*[]);}"'"'"']'
scan F2 "bỏ outline không có focus-visible cùng dòng" E 'outline:[[:space:]]*(none|0)|outline-none' 'focus-visible|focus:ring|focus:outline'
scan F3 "div/span bấm được" E '<(div|span)[^>]*onClick'
scan F4 "img thiếu alt" P '<img(?![^>]*\balt=)'
scan F4b "nút chỉ có icon (kiểm aria-label)" P '<(button|Button)\b(?![^>]*aria-label)[^>]*>\s*<[A-Z][A-Za-z]*Icon\b[^>]*/>\s*</(button|Button)>'
scan F5 "ô nhập (kiểm nhãn)" E '<(input|textarea|select)\b' 'aria-label|aria-labelledby|type=.(hidden|submit)'
scan F6 "animation (kiểm nhánh reduced-motion)" E '@keyframes|animation:|animate-(spin|bounce|pulse|ping|\[)|<motion\.' 'motion-reduce|motion-safe|prefers-reduced-motion|useReducedMotion'
# F11: `max-width` cố định không gây tràn nên không tính; `min-width` thì có.
scan F11 "tràn ngang ở màn nhỏ" E 'w-\[([5-9][0-9][0-9]|[0-9]{4})px\]|min-w-\[([5-9][0-9][0-9]|[0-9]{4})px\]|(^|[^-a-z]|min-)width:[[:space:]]*([5-9][0-9][0-9]|[0-9]{4})px|100vw|overflow-x:[[:space:]]*hidden'

# REFLEX — sửa hoặc giữ kèm lý do
scan R0 "màu literal (dự án có token thì dùng token)" E '#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(|(bg|text|border|from|to|via|ring|fill|stroke)-\[#' 'fill="(none|currentColor)"|stroke="(none|currentColor)"|^[^:]*\.(css|scss|sass|less):[0-9]+:[[:space:]]*--'
scan R1 "gradient chuyển sắc / chữ gradient" E '(from|via)-(purple|violet|indigo|fuchsia|pink)-|bg-clip-text|background-clip:[[:space:]]*text|linear-gradient\('
scan R2 "glow, bóng màu, vệt mờ" E 'shadow-(purple|violet|indigo|blue|cyan|pink|fuchsia)-|blur-3xl|blur-\[[0-9]{3}px\]|drop-shadow-\['
scan R3 "nhãn chữ HOA giãn chữ" E 'uppercase[^"'"'"']*tracking-|tracking-[^"'"'"']*uppercase|text-transform:[[:space:]]*uppercase'
scan R5 "meta nối ' · ', mũi tên dính chữ" E ' · |→|&rarr;|&middot;'
scan R6 "đánh số 01/02/03" E '>[[:space:]]*0[1-9][[:space:]]*<|["'"'"']0[1-9]["'"'"']'
scan R9 "chuyển động trang trí" E 'animate-(pulse|ping|bounce)|hover:scale|transition-all|transition:[[:space:]]*all'
scan R10 "giá trị lẻ ngoài thang" E '\b-?[mp][trblxy]?-\[[0-9]+px\]|\bgap-\[[0-9]+px\]'
scan R14 "chữ quảng cáo / chấm than / lorem" E '[Ss]eamless|[Uu]nlock|[Ss]upercharge|[Rr]evolutioni|[Gg]ame.?chang|AI-powered|[Ll]orem ipsum|![[:space:]]*<'
scan R15 "placeholder thay nội dung thật" E 'placeholder\.(com|co)|picsum|source\.unsplash|[Ff]eature [123]\b'
scan R17 "animate thuộc tính bố cục" E 'transition(-property)?:[^;]*(width|height|top|left|margin|padding)|transition-\[(width|height|top|left|margin|padding)' 'radix-accordion|radix-collapsible'
# R18: U+1F300–1FAFF (F0 9F 8C..AB xx) và U+2600–27BF (E2 98..9E xx), viết bằng byte UTF-8.
scan R18 "emoji làm icon / trang trí" B "$(printf '\360\237[\214-\253]|\342[\230-\236]')"

echo "== Tóm tắt (luật, số ứng viên, mô tả)"
printf '%s' "$summary"
echo
echo "Số ứng viên chưa phải số lỗi: xác nhận từng dòng theo floor.md. Luật chỉ đọc được (F9, F10, F12–F15, R4, R7, R8, R11–R13, R16) không quét: tự đọc phần đã sửa."

// bint-omp-hook v1 — do Bint sinh (bint init --hooks); đừng sửa tay: bint init ghi đè tệp này.
// Extension omp chuyển sự kiện của phiên sang `bint hook omp` (payload kiểu Claude Code qua stdin) và áp đầu ra
// (chặn công cụ, chèn ngữ cảnh, chặn kết thúc lượt). Lỗi của Bint không bao giờ làm gián đoạn agent.
import { spawn } from "node:child_process";

const BINT: string = __BINT_PATH__;
const TIMEOUT_MS = 10000;

function callBint(payload: Record<string, unknown>): Promise<any> {
	return new Promise(resolve => {
		let out = "";
		let done = false;
		const finish = (v: any) => {
			if (!done) {
				done = true;
				resolve(v);
			}
		};
		try {
			const child = spawn(BINT, ["hook", "omp"], { stdio: ["pipe", "pipe", "ignore"], windowsHide: true });
			const timer = setTimeout(() => {
				try {
					child.kill();
				} catch {}
				finish({});
			}, TIMEOUT_MS);
			child.stdout.on("data", (d: unknown) => {
				out += String(d);
			});
			child.on("error", () => {
				clearTimeout(timer);
				finish({});
			});
			child.on("close", () => {
				clearTimeout(timer);
				const line = out.trim().split("\n").pop() ?? "";
				try {
					finish(line ? JSON.parse(line) : {});
				} catch {
					finish({});
				}
			});
			child.stdin.on("error", () => {});
			child.stdin.end(JSON.stringify(payload));
		} catch {
			finish({});
		}
	});
}

function base(event: string, ctx: any): Record<string, unknown> {
	const sm = ctx?.sessionManager;
	let sid = "";
	let file = "";
	try {
		sid = sm?.getSessionId?.() ?? "";
		file = sm?.getSessionFile?.() ?? "";
	} catch {}
	return {
		hook_event_name: event,
		session_id: sid,
		transcript_path: file,
		cwd: ctx?.cwd ?? process.cwd(),
		model: ctx?.model?.id ?? "",
	};
}

function hso(out: any): any {
	return out && typeof out === "object" && out.hookSpecificOutput ? out.hookSpecificOutput : {};
}

function text(content: unknown): string {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	return content
		.map((c: any) => (c && c.type === "text" && typeof c.text === "string" ? c.text : ""))
		.filter(Boolean)
		.join("\n");
}

export default function bint(pi: any): void {
	let pending: string[] = [];
	let stopBlocked = false;

	pi.on("session_start", async (_event: any, ctx: any) => {
		const out = await callBint({ ...base("SessionStart", ctx), source: "startup" });
		const c = hso(out).additionalContext;
		if (typeof c === "string" && c.trim()) pending.push(c);
	});

	pi.on("before_agent_start", async (event: any, ctx: any) => {
		stopBlocked = false;
		const out = await callBint({ ...base("UserPromptSubmit", ctx), prompt: String(event?.prompt ?? "") });
		const c = hso(out).additionalContext;
		const parts = pending;
		pending = [];
		if (typeof c === "string" && c.trim()) parts.push(c);
		if (parts.length === 0) return;
		return { message: { customType: "bint-context", content: parts.join("\n\n"), display: false } };
	});

	pi.on("tool_call", async (event: any, ctx: any) => {
		const out = await callBint({
			...base("PreToolUse", ctx),
			tool_name: event?.toolName ?? "",
			tool_input: event?.input ?? {},
			tool_use_id: event?.toolCallId ?? "",
		});
		const h = hso(out);
		const reason = String(h.permissionDecisionReason ?? "Bint chặn công cụ này");
		if (h.permissionDecision === "deny") return { block: true, reason };
		if (h.permissionDecision === "ask") {
			let ok = false;
			if (ctx?.hasUI) {
				try {
					ok = (await ctx.ui.confirm("Bint", reason)) === true;
				} catch {}
			}
			if (!ok) return { block: true, reason };
		}
		if (typeof h.additionalContext === "string" && h.additionalContext.trim()) {
			return { additionalContext: h.additionalContext };
		}
	});

	pi.on("tool_result", async (event: any, ctx: any) => {
		const out = await callBint({
			...base(event?.isError ? "PostToolUseFailure" : "PostToolUse", ctx),
			tool_name: event?.toolName ?? "",
			tool_input: event?.input ?? {},
			tool_use_id: event?.toolCallId ?? "",
			tool_response: text(event?.content),
		});
		const c = hso(out).additionalContext;
		if (typeof c === "string" && c.trim()) return { additionalContext: c };
	});

	pi.on("session_stop", async (_event: any, ctx: any) => {
		const out = await callBint({ ...base("Stop", ctx), stop_hook_active: stopBlocked });
		if (out && out.decision === "block") {
			stopBlocked = true;
			return { decision: "block", reason: String(out.reason ?? "") };
		}
	});

	pi.on("session_shutdown", async (_event: any, ctx: any) => {
		await callBint({ ...base("SessionEnd", ctx), reason: "exit" });
	});
}

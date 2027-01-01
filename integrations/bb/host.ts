// Runs on the bb host, with the user's PATH, so `tackroom` resolves as it
// does in a shell there. A non-zero exit is a result, not an error: the
// server reads tackroom's own message from it.
import { spawn } from "node:child_process";
import { open } from "node:fs/promises";
import { homedir, hostname } from "node:os";
import { join } from "node:path";
import { experimental_defineHostEntry } from "@get-bb/plugin-sdk";
import { hostContract } from "./contract.js";

const MAX_OUTPUT = 4 << 20;
const MAX_TAIL_BYTES = 64 * 1024;

function expandHome(filePath: string) {
  if (filePath === "~") return homedir();
  if (filePath.startsWith("~/")) return join(homedir(), filePath.slice(2));
  return filePath;
}

function normalizeLogPath(rawPath: string) {
  let cleaned = rawPath.trim();
  if (cleaned.startsWith("file:")) cleaned = cleaned.slice(5);
  else if (cleaned.startsWith("append:")) cleaned = cleaned.slice(7);
  cleaned = expandHome(cleaned);
  if (!cleaned.startsWith("/")) {
    throw new Error(`Unsupported log destination: ${rawPath}`);
  }
  return cleaned;
}

export default experimental_defineHostEntry({
  contract: hostContract,
  handlers: {
    info: async () => ({
      hostName: hostname().replace(/\.local$/i, ""),
    }),

    run: ({ bin, args, timeoutMs }, context) =>
      new Promise((resolve, reject) => {
        const what = `tackroom ${args.slice(0, 2).join(" ")}`;
        // Its own process group, so a timeout or a cancel also stops what
        // tackroom started, such as a git clone or an ssh.
        const child = spawn(bin, args, {
          detached: true,
          stdio: ["ignore", "pipe", "pipe"],
        });
        let stdout = "";
        let stderr = "";
        let bytes = 0;
        let exitCode: number | null = null;
        let settled = false;

        const settle = (finish: () => void) => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          context.signal.removeEventListener("abort", onAbort);
          finish();
        };
        const abandon = () => {
          try {
            if (child.pid !== undefined) process.kill(-child.pid, "SIGKILL");
          } catch {
            // The group is already gone.
          }
          child.stdout.destroy();
          child.stderr.destroy();
        };
        const stop = (reason: unknown) => {
          abandon();
          settle(() => reject(reason));
        };
        const timer = setTimeout(() => {
          if (exitCode !== null) {
            abandon();
            const code = exitCode;
            settle(() => resolve({ exitCode: code, stdout, stderr }));
          } else stop(new Error(`${what} took longer than ${timeoutMs / 1000} s`));
        }, timeoutMs);
        const onAbort = () => stop(context.signal.reason);
        context.signal.addEventListener("abort", onAbort, { once: true });
        const tooLong = () => {
          if (bytes > MAX_OUTPUT)
            stop(new Error(`${what} printed more than 4 MiB`));
        };

        child.stdout.setEncoding("utf8");
        child.stderr.setEncoding("utf8");
        child.stdout.on("data", (chunk: string) => {
          stdout += chunk;
          bytes += Buffer.byteLength(chunk);
          tooLong();
        });
        child.stderr.on("data", (chunk: string) => {
          stderr += chunk;
          bytes += Buffer.byteLength(chunk);
          tooLong();
        });
        child.on("error", (error: NodeJS.ErrnoException) => {
          settle(() =>
            reject(
              error.code === "ENOENT"
                ? new Error(`${bin} is not on the PATH of the bb host`)
                : error,
            ),
          );
        });
        child.on("exit", (code) => {
          exitCode = code;
        });
        child.on("close", (code, signal) => {
          settle(() => {
            if (code !== null) resolve({ exitCode: code, stdout, stderr });
            else reject(new Error(`${what} was stopped by ${signal}`));
          });
        });
        if (context.signal.aborted) onAbort();
      }),

    tail: async ({ path: rawPath, lines }) => {
      const target = normalizeLogPath(rawPath);
      const fh = await open(target, "r");
      try {
        const st = await fh.stat();
        const size = st.size;
        if (size === 0) return { text: "", truncated: false };
        const readLen = Math.min(size, MAX_TAIL_BYTES);
        const start = size - readLen;
        // Read one preceding byte when start > 0 to tell whether the window
        // begins mid-line or right on a newline boundary.
        const probeBefore = start > 0 ? 1 : 0;
        const buf = Buffer.alloc(readLen + probeBefore);
        const { bytesRead } = await fh.read(buf, 0, readLen + probeBefore, start - probeBefore);
        if (bytesRead <= probeBefore) return { text: "", truncated: start > 0 };
        const startsMidLine = probeBefore === 1 && buf[0] !== 0x0a;
        const chunk = buf.subarray(probeBefore, bytesRead).toString("utf8");
        const allLines = chunk.split(/\r?\n/);
        if (chunk.endsWith("\n")) allLines.pop();
        let cleanLines = allLines;
        let droppedPartial = false;
        if (startsMidLine && allLines.length > 1) {
          cleanLines = allLines.slice(1);
          droppedPartial = true;
        }
        const tailLines = cleanLines.slice(-lines);
        return {
          text: tailLines.join("\n").trimEnd(),
          truncated: start > 0 || droppedPartial || cleanLines.length > lines,
        };
      } finally {
        await fh.close();
      }
    },
  },
});

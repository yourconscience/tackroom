// Runs on the bb host, with the user's PATH, so `tackroom` resolves as it
// does in a shell there. A non-zero exit is a result, not an error: the
// server reads tackroom's own message from it.
import { spawn } from "node:child_process";
import { experimental_defineHostEntry } from "@get-bb/plugin-sdk";
import { hostContract } from "./contract.js";

const MAX_OUTPUT = 4 << 20;

export default experimental_defineHostEntry({
  contract: hostContract,
  handlers: {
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
        // Kills the group and stops reading what is left on the pipes.
        const abandon = () => {
          try {
            if (child.pid !== undefined) process.kill(-child.pid, "SIGKILL");
          } catch {
            // The group is already gone.
          }
          child.stdout.destroy();
          child.stderr.destroy();
        };
        // Settles at once: a child that left the group can keep the pipes
        // open, and then "close" never comes.
        const stop = (reason: unknown) => {
          abandon();
          settle(() => reject(reason));
        };
        const timer = setTimeout(() => {
          // tackroom itself finished; only something it left holds the
          // output open, so its result stands.
          if (exitCode !== null) {
            abandon();
            const code = exitCode;
            settle(() => resolve({ exitCode: code, stdout, stderr }));
          } else stop(new Error(`${what} took longer than ${timeoutMs / 1000} s`));
        }, timeoutMs);
        // A cancelled call, not a timeout.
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
  },
});

// Runs on the bb host, with the user's PATH, so `tackroom` resolves as it
// does in a shell there. A non-zero exit is a result, not an error: the
// server reads tackroom's own message from it.
import { execFile } from "node:child_process";
import { experimental_defineHostEntry } from "@get-bb/plugin-sdk";
import { hostContract } from "./contract.js";

export default experimental_defineHostEntry({
  contract: hostContract,
  handlers: {
    run: ({ bin, args, timeoutMs }, context) =>
      new Promise((resolve, reject) => {
        execFile(
          bin,
          args,
          { timeout: timeoutMs, maxBuffer: 4 << 20, signal: context.signal },
          (error, stdout, stderr) => {
            if (error === null) {
              resolve({ exitCode: 0, stdout, stderr });
            } else if (typeof error.code === "number") {
              resolve({ exitCode: error.code, stdout, stderr });
            } else if (error.code === "ENOENT") {
              reject(new Error(`${bin} is not on the PATH of the bb host`));
            } else if (error.code === "ERR_CHILD_PROCESS_STDIO_MAXBUFFER") {
              reject(
                new Error(
                  `tackroom ${args.slice(0, 2).join(" ")} printed more than 4 MiB`,
                ),
              );
            } else if (error.code === "ABORT_ERR") {
              // A cancelled call, not a timeout.
              reject(error);
            } else if (error.killed) {
              reject(
                new Error(
                  `tackroom ${args.slice(0, 2).join(" ")} took longer than ${timeoutMs / 1000} s`,
                ),
              );
            } else {
              reject(error);
            }
          },
        );
      }),
  },
});

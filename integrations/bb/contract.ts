// What the server asks the bb host to run: one tackroom command, as the
// Claude Code pane's $.process.run and the Herdr panel's process calls do.
import { defineRpcContract } from "@get-bb/plugin-sdk";
import { z } from "zod";

export const hostContract = defineRpcContract({
  run: {
    input: z
      .object({
        bin: z.string().min(1),
        args: z.array(z.string()),
        timeoutMs: z.number().int().positive(),
      })
      .strict(),
    output: z
      .object({
        exitCode: z.number().int(),
        stdout: z.string(),
        stderr: z.string(),
      })
      .strict(),
  },
});

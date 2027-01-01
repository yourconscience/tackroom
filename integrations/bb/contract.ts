// What the server asks the bb host to run: tackroom commands and bounded log
// tails for local cron jobs returned by the last scan.
import { defineRpcContract } from "@get-bb/plugin-sdk";
import { z } from "zod";

export const hostContract = defineRpcContract({
  info: {
    input: z.null(),
    output: z.object({ hostName: z.string() }).strict(),
  },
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
  tail: {
    input: z
      .object({
        path: z.string().min(1).max(1000),
        lines: z.number().int().min(1).max(200),
      })
      .strict(),
    output: z
      .object({
        text: z.string(),
        truncated: z.boolean(),
      })
      .strict(),
  },
});

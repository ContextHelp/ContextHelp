import { defineCollection } from "astro:content";
import { ctxtLoader } from "../../../src/index.ts";

export const collections = {
  ctxt: defineCollection({
    loader: ctxtLoader({
      url: process.env["CTXT_FIXTURE_URL"] as string,
      topics: ["topic-a"],
      pageSize: 2,
      fullResyncEvery: { builds: 3 },
    }),
  }),
};

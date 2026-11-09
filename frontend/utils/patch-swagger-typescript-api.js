/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

"use strict";

// swagger-typescript-api passes ext:"ts" (no leading dot) to path.format(), which
// produces filenames like "abc123ts" instead of "abc123.ts". Biome v2 then fails
// to format because it can't determine the language from the dotless path.
// This script patches the ESM bundle after yarn install.

const fs = require("fs");
const path = require("path");

const bundlePath = path.resolve(
  __dirname,
  "../node_modules/swagger-typescript-api/dist/src-Dzta9jYV.mjs",
);

if (!fs.existsSync(bundlePath)) {
  // Bundle filename is hash-based and may change on upgrade — find it dynamically.
  const distDir = path.resolve(
    __dirname,
    "../node_modules/swagger-typescript-api/dist",
  );
  const mjs = fs
    .readdirSync(distDir)
    .find(
      (f) => f.startsWith("src-") && f.endsWith(".mjs") && !f.endsWith(".map"),
    );
  if (!mjs) {
    console.warn(
      "patch-swagger-typescript-api: bundle not found, skipping patch",
    );
    process.exit(0);
  }
}

const target = fs.existsSync(bundlePath)
  ? bundlePath
  : (() => {
      const distDir = path.resolve(
        __dirname,
        "../node_modules/swagger-typescript-api/dist",
      );
      const mjs = fs
        .readdirSync(distDir)
        .find(
          (f) =>
            f.startsWith("src-") && f.endsWith(".mjs") && !f.endsWith(".map"),
        );
      return path.join(distDir, mjs);
    })();

const original = fs.readFileSync(target, "utf8");
const patched = original.replace(/ext: "ts"\b/g, 'ext: ".ts"');

if (original === patched) {
  console.log(
    "patch-swagger-typescript-api: already patched or pattern not found",
  );
} else {
  fs.writeFileSync(target, patched, "utf8");
  console.log("patch-swagger-typescript-api: patched", path.basename(target));
}

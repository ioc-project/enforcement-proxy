/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

"use strict";

const shell = require("shelljs");
const fs = require("fs");
const path = require("path");

(async () => {
  try {
    const chalk = (await import("chalk")).default;
    shell.echo(chalk.blue("Start generate bff..."));

    const PROXY_V1_GENERATED_PATH = "ioc/proxy/v1";

    async function doConvert(inputDir, outputDir) {
      shell.mkdir("-p", `./src/api/generated/${outputDir}`);
      const files = fs.readdirSync(inputDir);
      for (const file of files) {
        const filePath = path.join(inputDir, file);
        if (!fs.lstatSync(filePath).isFile()) continue;
        const document = JSON.parse(fs.readFileSync(filePath, "utf8"));
        if (Object.keys(document.paths ?? {}).length === 0) {
          shell.echo(
            chalk.grey(`Skipping endpoint-free OpenAPI document ${file}.`),
          );
          continue;
        }
        const baseName = file.replace(".swagger.json", "");
        if (
          shell.exec(
            `swagger-typescript-api generate -p ./${filePath} -o ./src/api/generated/${outputDir} -n ${baseName}.api.ts --axios`,
          ).code !== 0
        ) {
          shell.echo(
            chalk.red(`Error: swagger-typescript-api failed for ${file}.`),
          );
        }
      }
    }

    shell.echo(chalk.grey("Generating the code..."));
    shell.rm("-rf", "./generated");

    shell.cd("../../backend/api/spec");
    if (
      shell.exec("buf generate --template buf.gen.openapiv2.yaml").code !== 0
    ) {
      shell.echo(chalk.red("Error: buf generate failed."));
      shell.exit(1);
    }

    shell.cd("../../../frontend");
    shell.rm("-rf", "./src/api/generated");
    await doConvert(`generated/openapi/${PROXY_V1_GENERATED_PATH}`, "proxy");
    shell.rm("-rf", "./generated");
    shell.exec("yarn run format");
    shell.echo(chalk.green("Generate bff completed."));
  } catch (error) {
    shell.echo(`Generate bff failed due to: ${error}`);
    shell.exit(1);
  }
})();

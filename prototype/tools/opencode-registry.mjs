// 核对 opencode-support 登记的标本图：不开浏览器，不写文件。
//   node tools/opencode-registry.mjs
// 设计文档有两种登记行：逐卡表把 blob 的前 12 位写在链接文字里，总览表把整个 blob 写在行末。
// 每张图必须登记且只登记一次，登记的 blob 与文件相同。
import { createHash } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const ux = new URL("../../docs/topics/opencode-support/ux/", import.meta.url);
const gitBlob = (bytes) => createHash("sha1").update(`blob ${bytes.length}\0`).update(bytes).digest("hex");

export function registryProblems(directory = ux) {
  const registered = [];
  for (const name of readdirSync(directory).filter((file) => file.endsWith(".md"))) {
    for (const line of readFileSync(new URL(name, directory), "utf8").split("\n").filter((text) => text.startsWith("|"))) {
      const cards = [...line.matchAll(/\[`([0-9a-f]{12})`\]\((prototype\/[^)]+\.png)\)/g)].map(([, blob, path]) => ({ name, path, blob }));
      const overview = line.match(/\]\((prototype\/[^)]+\.png)\).*\| `([0-9a-f]{40})` \|$/);
      registered.push(...cards, ...(overview ? [{ name, path: overview[1], blob: overview[2] }] : []));
    }
  }
  const files = readdirSync(new URL("prototype/", directory), { recursive: true }).filter((file) => file.endsWith(".png")).map((file) => `prototype/${file}`);
  const problems = files.flatMap((path) => {
    const rows = registered.filter((row) => row.path === path);
    if (rows.length !== 1) return [`${path}: registered ${rows.length} times`];
    const actual = gitBlob(readFileSync(new URL(path, directory)));
    return actual.startsWith(rows[0].blob) ? [] : [`${path}: ${rows[0].name} has ${rows[0].blob}, the file is ${actual}`];
  });
  for (const { name, path } of registered) if (!files.includes(path)) problems.push(`${path}: ${name} registers a missing file`);
  return { problems, count: files.length };
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const { problems, count } = registryProblems();
  for (const problem of problems) console.log(`FAIL ${problem}`);
  console.log(`${count} registered images checked, ${problems.length} problems`);
  process.exit(problems.length ? 1 : 0);
}

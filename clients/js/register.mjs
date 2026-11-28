// node --import <this file>: lets any script, anywhere, import
// "@iodesystems/dun-mcp[/...]" (Node's ESM ignores NODE_PATH). Node >= 18.19.
import { register } from "node:module";
register("./hooks.mjs", import.meta.url);

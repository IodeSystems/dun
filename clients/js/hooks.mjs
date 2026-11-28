// Resolve hook: "@iodesystems/dun-mcp[/sub]" -> this package, whatever the importer's location.
const NAME = "@iodesystems/dun-mcp";
export function resolve(specifier, context, nextResolve) {
  if (specifier === NAME || specifier.startsWith(NAME + "/")) {
    // Parent = a file in this package: package self-reference applies its "exports".
    return nextResolve(specifier, { ...context, parentURL: import.meta.url });
  }
  return nextResolve(specifier, context);
}

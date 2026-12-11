// Attachments for a prompt: files picked (long press on Send), dropped or
// pasted, turned into ACP content blocks the agent said it takes.
//
// ACP (prompt-turn content): every agent takes text and resource_link;
// image and embedded resources only when its promptCapabilities say so. A
// browser file has no path the agent can read, so a resource_link is no
// use: a text file goes as an embedded resource (or as text in an
// <attachment name="…"> tag when the agent takes no embedded context), an
// image as an image block, and anything else is refused with the reason.

export interface PromptCaps {
  image?: boolean;
  embeddedContext?: boolean;
}

export interface Attachment {
  id: string;
  name: string;
  size: number;
  kind: "image" | "text";
  block: any; // the ACP content block
  preview?: string; // an object URL for an image's thumbnail
}

/** The most one file may be; the gateway takes 32 MiB per message. */
export const MAX_FILE = 10 << 20;
/** The most a text file may be to go into the prompt. */
export const MAX_TEXT = 1 << 20;

const textTypes = /^(text\/|application\/(json|xml|javascript|typescript|x-sh|x-yaml|yaml|toml|x-toml|sql|graphql))/;
const textExt =
  /\.(txt|md|markdown|go|ts|tsx|js|jsx|mjs|cjs|json|ya?ml|toml|ini|cfg|conf|py|rb|rs|java|kt|kts|c|h|cc|cpp|hpp|cs|swift|sh|bash|zsh|fish|sql|html?|css|scss|less|xml|svg|csv|tsv|log|diff|patch|env|gitignore|dockerfile|makefile|mk|lua|php|pl|r|scala|clj|ex|exs|erl|hs|ml|nix|proto|graphql|tf|vue|svelte)$/i;

/** What a file can go as: an image, text, or why not. */
export function classify(name: string, mime: string, size: number, caps: PromptCaps): "image" | "text" | string {
  if (size > MAX_FILE) return `${name} is larger than ${MAX_FILE >> 20} MiB`;
  if (mime.startsWith("image/") && mime !== "image/svg+xml") {
    return caps.image ? "image" : `this agent takes no images (${name})`;
  }
  if (textTypes.test(mime) || textExt.test(name) || /^[^.]*$/.test(name)) {
    return size > MAX_TEXT ? `${name} is larger than ${MAX_TEXT >> 20} MiB of text` : "text";
  }
  return `${name} is not text or an image`;
}

/** The text of bytes, or null when they are not UTF-8 text. */
export function decodeText(bytes: Uint8Array): string | null {
  if (bytes.includes(0)) return null;
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return null;
  }
}

/** The block for a text file. */
export function textBlock(name: string, mime: string, text: string, caps: PromptCaps): any {
  if (caps.embeddedContext) {
    return { type: "resource", resource: { uri: "attachment:///" + encodeURIComponent(name), mimeType: mime || "text/plain", text } };
  }
  return { type: "text", text: `<attachment name="${name.replace(/"/g, "'")}">\n${text}\n</attachment>` };
}

let seq = 0;

/** Reads files into attachments; refusals come back as reasons. */
export async function attach(files: Iterable<File>, caps: PromptCaps): Promise<{ ok: Attachment[]; refused: string[] }> {
  const ok: Attachment[] = [];
  const refused: string[] = [];
  for (const f of files) {
    const name = f.name || (f.type.startsWith("image/") ? "pasted image" : "pasted file");
    const k = classify(name, f.type, f.size, caps);
    const bytes = new Uint8Array(await f.arrayBuffer());
    if (k === "image") {
      ok.push({
        id: "a" + ++seq,
        name,
        size: f.size,
        kind: "image",
        block: { type: "image", mimeType: f.type, data: base64(bytes) },
        preview: URL.createObjectURL(f),
      });
    } else if (k === "text") {
      const text = decodeText(bytes);
      if (text === null) refused.push(`${name} is not text`);
      else ok.push({ id: "a" + ++seq, name, size: f.size, kind: "text", block: textBlock(name, f.type, text, caps) });
    } else {
      refused.push(k);
    }
  }
  return { ok, refused };
}

function base64(bytes: Uint8Array): string {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

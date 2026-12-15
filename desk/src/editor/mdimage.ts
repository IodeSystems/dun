// Images in a markdown file shown as it reads (RenderedMd.tsx): a relative
// or absolute path is the file on its host, beside the markdown file, read
// through the gateway's /fs/image (the desk's image loader: the tunnel in
// the hostless app, cached and bounded); a web image loads only as the
// desk's image policy allows, else its alt text and a click to load it.

import { $view } from "@milkdown/kit/utils";
import { htmlSchema, imageSchema } from "@milkdown/kit/preset/commonmark";
import { acquire } from "../images/load";
import { loadOnce, remoteAllowed } from "../images/policy";

/** The image's path on the host, src read beside the markdown file at mdPath; null: a web or data URL (exported for tests). */
export function imagePath(src: string, mdPath: string): string | null {
  if (!src || /^[a-z][a-z0-9+.-]*:/i.test(src) || src.startsWith("//")) return null;
  let p = decodeURI(src.split(/[?#]/)[0]);
  if (!p.startsWith("/")) p = mdPath.replace(/[^/]*$/, "") + p;
  const out: string[] = [];
  for (const part of p.split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") out.pop();
    else out.push(part);
  }
  return "/" + out.join("/");
}

/** An HTML <img> alone (READMEs size images so): its src and alt, else null (exported for tests). */
export function htmlImg(html: string): { src: string; alt: string; title: string } | null {
  const t = html.trim();
  if (!/^<img\s[^<>]*\/?>$/i.test(t)) return null;
  const doc = new DOMParser().parseFromString(t, "text/html");
  const img = doc.querySelector("img");
  const src = img?.getAttribute("src");
  return img && src ? { src, alt: img.getAttribute("alt") ?? "", title: img.getAttribute("title") ?? "" } : null;
}

/** The node views: host and the markdown file's path say where a path is. */
export function imageView(host: string, mdPath: string) {
  return [imageNode(host, mdPath), htmlNode(host, mdPath)];
}

// HTML in the file: a lone <img> is shown as the image; anything else as
// its source, as Milkdown shows it.
function htmlNode(host: string, mdPath: string) {
  return $view(htmlSchema.node, () => (node) => {
    const img = htmlImg(node.attrs.value);
    if (!img) {
      const dom = Object.assign(document.createElement("span"), { className: "mdHtml mono", textContent: node.attrs.value });
      return { dom, ignoreMutation: () => true };
    }
    return imageDom(host, mdPath, { attrs: img, type: node.type }, (n) => (n.type === node.type ? htmlImg(n.attrs.value) : null));
  });
}

function imageNode(host: string, mdPath: string) {
  return $view(imageSchema.node, () => (node) => imageDom(host, mdPath, { attrs: node.attrs as Attrs, type: node.type }, (n) => (n.type === node.type ? (n.attrs as Attrs) : null)));
}

type Attrs = { src: string; alt: string; title?: string };

function imageDom(host: string, mdPath: string, node: { attrs: Attrs; type: unknown }, attrsOf: (n: any) => Attrs | null) {
  const dom = document.createElement("span");
  dom.className = "mdImg";
  let release = () => {};
  let alive = true;
  const show = (src: string, alt: string) => {
    release();
    release = () => {};
    dom.replaceChildren();
    const img = document.createElement("img");
    img.alt = alt;
    if (node.attrs.title) img.title = node.attrs.title;
    const path = imagePath(src, mdPath);
    const fail = (why: string) => {
      dom.replaceChildren(Object.assign(document.createElement("span"), { className: "muted small", textContent: `[${alt || src}: ${why}]` }));
    };
    if (path) {
      void acquire({ kind: "path", path }, host, "full").then(
        (l) => {
          if (!alive) return l.release();
          release = l.release;
          img.src = l.url;
          dom.append(img);
        },
        (e: Error) => alive && fail(e.message),
      );
    } else if (src.startsWith("data:image/") || remoteAllowed(src, "file:" + host + ":" + mdPath)) {
      img.src = src;
      dom.append(img);
    } else {
      const b = Object.assign(document.createElement("button"), { className: "tbtn", textContent: `Load image${alt ? ": " + alt : ""}`, title: src });
      b.onmousedown = (e) => e.preventDefault();
      b.onclick = () => {
        loadOnce(src);
        show(src, alt);
      };
      dom.append(b);
    }
  };
  show(node.attrs.src, node.attrs.alt);
  let attrs = node.attrs;
  return {
    dom,
    update: (n: any) => {
      const a = attrsOf(n);
      if (!a) return false;
      if (a.src !== attrs.src || a.alt !== attrs.alt) show(a.src, a.alt);
      attrs = a;
      return true;
    },
    destroy: () => {
      alive = false;
      release();
    },
    ignoreMutation: () => true,
  };
}

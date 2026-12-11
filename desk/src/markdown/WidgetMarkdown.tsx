// A message that writes Generative Markdown (flowdown's widgets: <form>,
// <input>, <checkbox>, <button>, <state>, …), drawn by flowdown's renderer
// with the desk's links, images, code, diagrams, tables and forms, and
// the desk's policy (widgets.ts): a send is shown to the person, who sends
// it as their next message; values stay in the page; of the app's actions
// only copy runs. Raw HTML is dropped, not drawn. Loaded only for such a
// message (Markdown.tsx).

import { useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { Markdown as Flowdown, type MarkdownComponents } from "@localix-ai/flowdown";
import { widgets, type Value, type WidgetEvent } from "@localix-ai/flowdown/widgets";
import { widgetsComponents, WidgetsProvider } from "@localix-ai/flowdown/widgets/react";
import "@localix-ai/flowdown/widgets.css";
import { DiagramBlock } from "./DiagramBlock";
import { FormHostContext, ItemAt } from "./formhost";
import { Copy, Fenced, Img, Link, Table } from "./Markdown";
import { policy, recordSent, sendMessage, sentFor, type Sent } from "./widgets";
import "./widgets.css";

/** What the desk reads: layout, figures, inputs, forms, state and logic; no coloured words. */
const extensions = [widgets({ sections: ["layout", "figures", "input", "forms", "state", "logic", "actions"], colors: false })];

interface FlowNode {
  lang?: string;
  meta?: string;
  value?: string;
}

function components(text: string, cwd: string, host: string): MarkdownComponents {
  return {
    ...widgetsComponents,
    a: ({ href, children }: { href?: string; children?: ReactNode }) => (
      <Link href={href} cwd={cwd} host={host}>
        {children}
      </Link>
    ),
    img: ({ src, alt }: { src?: unknown; alt?: string }) => <Img src={src} alt={alt} cwd={cwd} host={host} />,
    pre: ({ node }: { node?: FlowNode }) => <Fenced lang={node?.lang ?? ""} meta={node?.meta ?? ""} body={node?.value ?? ""} whole={text} cwd={cwd} host={host} />,
    table: ({ children }: { children?: ReactNode }) => <Table>{children}</Table>,
    diagram: ({ source }: { source: string }) => <DiagramBlock text={source} copy={<Copy text={source} />} />,
  };
}

export default function WidgetMarkdown({ text, cwd, host }: { text: string; cwd: string; host: string }) {
  const fh = useContext(FormHostContext);
  const at = useContext(ItemAt);
  const comps = useMemo(() => components(text, cwd, host), [text, cwd, host]);
  const [sent, setSent] = useState<Sent | null>(() => (fh ? sentFor(fh.skey, text) : null));
  const [asking, setAsking] = useState<{ message: string; state: Record<string, unknown>; done: (yes: boolean) => void } | null>(null);
  const values = useRef<Record<string, unknown>>(sent?.state ?? {});
  const [round, setRound] = useState(0);

  const pol = useMemo(
    () =>
      policy(
        (e: WidgetEvent) =>
          new Promise<boolean>((done) => {
            if (e.type !== "send" || !fh?.send || sent) return done(false);
            setAsking({ message: sendMessage(e.text, e.data), state: { ...values.current }, done });
          }),
      ),
    [fh, sent],
  );
  const onEvent = (e: WidgetEvent) => {
    if (e.type === "state") values.current = e.state;
    else if (e.type === "action" && e.name === "copy") void navigator.clipboard?.writeText(String(e.args[0] ?? ""));
  };
  const answer = (yes: boolean) => {
    if (!asking) return;
    asking.done(yes);
    setAsking(null);
    if (!yes || !fh?.send) {
      // flowdown's <form> takes no more once submitted: draw it again, as it was.
      setRound((r) => r + 1);
      return;
    }
    const s: Sent = { text: asking.message, state: asking.state };
    recordSent(fh.skey, text, s);
    setSent(s);
    fh.send(asking.message);
  };

  return (
    <div className={"mdWidgets" + (sent ? " answered" : "")} data-at={at}>
      <div inert={!!sent || !!asking || !fh?.send}>
        <WidgetsProvider key={round} state={(sent?.state ?? (round ? values.current : undefined)) as Record<string, Value> | undefined} policy={pol} onEvent={onEvent}>
          <Flowdown className="md" html={false} extensions={extensions} components={comps}>
            {text}
          </Flowdown>
        </WidgetsProvider>
      </div>
      {asking && (
        <div className="ask mdwSend" role="dialog" aria-label="Send this message?">
          <div className="askHead ffHead">
            <span className="ffWho">Send to {fh?.agent ?? "the agent"}</span>
            <span className="ffWhere">as your next message</span>
          </div>
          <pre className="mdwText">{asking.message}</pre>
          <div className="askButtons">
            <button type="button" onClick={() => answer(false)}>
              Cancel
            </button>
            <span className="grow" />
            <button type="button" className="primary" autoFocus onClick={() => answer(true)}>
              Send
            </button>
          </div>
        </div>
      )}
      {sent && <div className="ffDesc mdwDone">Sent as your next message.</div>}
    </div>
  );
}

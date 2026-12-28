// The window view contract (docs/dun-acp.md "The phone shell"; Carl
// 2026-12-27, the architect's first change): what a window fills, drawn by
// a frame. The phone's frame is its Shell (phone/Shell.tsx); the desktop's
// Tile is the second, later. A window renders its frame in its own scope,
//
//   const Frame = useFrame();
//   if (Frame) return <Frame title=… views=… foot=…>{content}</Frame>;
//
// and the frame comes from context: Phone provides the Shell. With no
// frame the window draws as it did. Which kinds draw through it: kinds.ts.

import { createContext, useContext, type ComponentType, type ReactNode } from "react";
import type { Row } from "../tiles/cbar";

/** One view of the thing on screen (Page, Chat): its tab's words and its body, the content's one scroll owner. */
export interface View {
  id: string;
  label: string;
  /** After the label, quiet: "1 new". */
  note?: string;
  body: ReactNode;
}

/** What a window fills. */
export interface WinView {
  /** One line; cut with an end ellipsis. */
  title: string;
  /** The thing this one is a child of: its status light and name before the title; a tap on either goes up. */
  parent?: { name: string; dot: string; up: () => void };
  /** The chat whose panel the bar's far right opens (its details: Needs you, Resources). */
  panel?: string;
  /** Info's dot: a state that needs the person (reconnecting, ended); none otherwise. */
  mark?: string;
  /** Info: who and where, and the acts that are not the screen's verdict (reload, open elsewhere). */
  info?: Row[];
  /** Two or three views of the one thing on screen; none: children is the content. */
  views?: View[];
  /** The view shown first. */
  first?: string;
  /** Told which view is shown, as it changes (a chat read only while its view is shown). */
  onView?: (id: string) => void;
  /** The composer bound to a chat, or the verdict's action bar. */
  foot?: ReactNode;
  children?: ReactNode;
}

export type Frame = ComponentType<WinView>;

const FrameContext = createContext<Frame | null>(null);

/** The frame a window draws through here, null for none (it draws as before). */
export function useFrame(): Frame | null {
  return useContext(FrameContext);
}

/** Puts frame f around the windows under it (Phone: the Shell). */
export function FrameProvider({ frame, children }: { frame: Frame; children: ReactNode }) {
  return <FrameContext.Provider value={frame}>{children}</FrameContext.Provider>;
}

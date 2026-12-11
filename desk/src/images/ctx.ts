// What a thumbnail knows of where it is shown (images/): the session (for
// "always load in this session"), the images of its card or message (the
// set the viewer pages through), and every image in the session.

import { createContext } from "react";
import type { SetEntry } from "./set";

/** The session whose log this is (its key): "always load in this session". */
export const ImageScope = createContext("");

/** The images of the card or message a thumbnail is in (set.ts itemImages); null outside one. */
export const ImageSet = createContext<SetEntry[] | null>(null);

/** Every image in the session, in log order (set.ts sessionImages), when asked; null outside a session. */
export const SessionImages = createContext<(() => SetEntry[]) | null>(null);

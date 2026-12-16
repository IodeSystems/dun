// The landing page reaching for a system's state: not allowed.
import { get } from "../../src/relay/app"; // must fail: TS6307

export const leak = () => get().sys?.name;

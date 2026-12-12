// Imported first by main.tsx: the debug recorder's page hooks go in before
// any other module runs (imports run in order), so no fetch or socket is missed.
import { install } from "./instrument";

install();

// The Tasks view (the Plans window's "tasks"; Carl 2026-12-17): the
// summary the side bar's Tasks heading shows, then every open plan as the
// side bar rows it, each with its tracked work under its count, shut until
// the count is clicked (nav/TreeRows.tsx). A plan's row opens the plan.

import { Fragment } from "react";
import { navModel } from "../nav/model";
import { useFavorites } from "../nav/favorites";
import { planTree, summaryText, tasksOf } from "../nav/tree";
import { openItem, SessTree, TreeToggle } from "../nav/TreeRows";
import { useHostLoops, useLogged } from "../recent";
import * as store from "../store";
import { asksText, planName, progressText, runText, type Plan, type PlanAsk } from "./plans";
import "../nav/nav.css";

export function TasksView({ plans, asks }: { plans: Plan[]; asks: PlanAsk[] }) {
  const st = store.useStore((s) => s);
  const logged = useLogged(st);
  const favs = useFavorites();
  const loops = useHostLoops();
  const m = navModel(st, logged, favs, loops);
  const how = st.phone ? "tab" : "new";
  return (
    <div className="pane plansWin" aria-label="Tasks">
      <h2 className="plHead">Tasks</h2>
      <p className="tkSummary">{plans.length ? summaryText(tasksOf(m, plans, asks)) : "No tasks running."}</p>
      {plans.length > 0 && (
        <ul className="navList tkList">
          {plans.map((p) => {
            const items = planTree(p, plans, m);
            const tkey = "plan:" + p.host + "\n" + p.session;
            const n = planName(p);
            const run = runText(p);
            return (
              <Fragment key={p.host + "\n" + p.session}>
                <li className={"tkPlan" + (items.length ? " hasTree" : "")}>
                  <div className="navTreeLine">
                    <button className="navB navPlan" onClick={() => store.openPlan(p.host, p.session, how)} title={[p.goal, `${p.closed} of ${p.total} steps`, run, p.host].filter(Boolean).join(" · ")}>
                      <span className="navT">
                        <span className="navFolder">{n.folder}</span>
                        {n.short && " " + n.short}
                      </span>
                      <span className="navM">
                        {progressText(p)}
                        {run && " · " + run}
                        {p.asks > 0 && <span className="navAsks"> · {asksText(p.asks)}</span>}
                      </span>
                    </button>
                    <TreeToggle tkey={tkey} items={items} name={n.short ? `${n.folder} ${n.short}` : n.folder} />
                  </div>
                </li>
                <SessTree tkey={tkey} items={items} onOpen={(it) => openItem(it, how)} />
              </Fragment>
            );
          })}
        </ul>
      )}
    </div>
  );
}

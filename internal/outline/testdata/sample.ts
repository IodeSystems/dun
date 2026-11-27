import { x } from "./x";

/** A thing. */
export interface Thing {
  name: string;
  size?: number;
}

const re = /}{/g;

export class Store {
  private items: Thing[] = [];

  constructor(private readonly dir: string) {}

  @memo
  get count(): number {
    return this.items.length;
  }

  async add(t: Thing): Promise<void> {
    const s = `${t.name} {`;
    this.items.push(t);
  }
}

export function helper(a: number) {
  return { a };
}

export default function () {}

export type Id = string | number;

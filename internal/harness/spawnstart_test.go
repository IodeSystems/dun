package harness

// A start that panics holds no slot for good (Carl 2026-12-23: two starts
// hung before their child was on record, and every later spawn queued
// behind them for days). Each start is said to the parent when it fails.

# Stage 5 zoom-out (summary): 1 Blocker, 4 Major
F-1 Blocker: never-placeable jobs fill per-type batch (and fifo_pull window) forever; fix by static-fit prefilter in candidate SQL; threat row; OV-14 vs A4 conflict.
F-2 Major: OD-22 "fixed" vs ADR-0022 Q5 "no fixed reserve" conflict; drop RESERVE_PERCENT=0 sentence; ask owner.
F-3 Major: downstream sections assume option A (benchmark metric for B/C, C legacy scoring, V2-3c per-option).
F-4 Major: CPU via load_1m is smoothed and breaks post-sample argument; recommend memory-only first version.
F-5 Major: OV-1 reasoning wrong; requirement is cool-down > telemetry interval; validate.
F-6..F-10 Nits: poll-time live sample alternative; S1 restated over E(t,j); single-value strategy vars; s6 reuse domain fn; key case-insensitivity.

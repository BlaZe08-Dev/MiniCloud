# Stage 9 implementation readiness (summary): 1 Blocker, 9 Major, 6 Nit
IR-1 Blocker: node columns for zero-demand jobs; own-arm mismatch rule would dishonour zero-demand reservations.
IR-2 OV dependencies per slice; IR-3 null hardware/telemetry fields per dimension; IR-4 placement settings defaults, partial config;
IR-5 R11/R12 need pure-function killers in V2-3a; IR-6 ADR-0022 14.4/14.5 mapping to slices; IR-7 new guards need tests/mutants tables;
IR-8 own-arm node mismatch writes ambiguous; IR-9 v1.2.0 compat test mechanism; IR-10 decline SET lists/events;
IR-11 rounding; IR-12 logical_cores source, reason precedence; IR-13 checks_resources always true?; IR-14 constraint-only lock; IR-15 builders, split V2-3d; IR-16 nodes.id type.

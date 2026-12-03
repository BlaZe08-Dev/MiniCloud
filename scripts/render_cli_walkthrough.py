#!/usr/bin/env python3
"""Render a GIF from a fresh, successful live make demo capture.

All job IDs, timestamps, worker status, attempts and results come from captured
CLI stdout. The renderer refuses incomplete or unsuccessful demo runs.
"""
from __future__ import annotations
import re, sys, textwrap
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
RAW = Path(sys.argv[1]).read_text(encoding="utf-8", errors="replace")
DEMO = (ROOT / "scripts/demo.sh").read_text(encoding="utf-8")
LINES = RAW.splitlines()
OUT = Path(sys.argv[2])

if "=== MiniCloud Local Core Demo Completed Successfully! ===" not in RAW:
    raise SystemExit("Refusing to render: live demo did not finish successfully.")

def marker_index(marker):
    for i, line in enumerate(LINES):
        if marker in line: return i
    raise SystemExit(f"Missing live demo marker: {marker}")

def block_at(start, heading):
    for i in range(start, len(LINES)):
        if LINES[i].startswith(heading):
            out = []
            for line in LINES[i:]:
                if not line.strip(): break
                out.append(line)
            if out: return out
    raise SystemExit(f"Missing live CLI output: {heading}")

def blocks_after(marker, heading, count):
    cursor = marker_index(marker)
    result = []
    for _ in range(count):
        b = block_at(cursor, heading)
        result.append(b)
        cursor = LINES.index(b[-1], cursor) + 1
    return result

def submit(n, task):
    start = marker_index(f">> Submitting Job {n} ({task})...")
    out = block_at(start, "Job Submitted Successfully!")
    match = re.search(r"^  ID:\s+(job_[A-Za-z0-9_]+)$", "\n".join(out), re.M)
    if not match: raise SystemExit(f"Missing real job ID for {task}")
    cmd = re.search(rf"SUBMIT{n}=\$\((\.\/bin\/mc submit --task {re.escape(task)} --payload '[^']+')\)", DEMO)
    if not cmd: raise SystemExit(f"Cannot locate actual {task} command in scripts/demo.sh")
    return match.group(1), [cmd.group(1), *out]

jobs = [submit(1, "echo"), submit(2, "sha256_loop"), submit(3, "sleep")]
ids = [x[0] for x in jobs]
worker = block_at(marker_index(">> Checking registered workers:"), "Registered Workers (")
final_worker = block_at(marker_index(">> Final Workers Status:"), "Registered Workers (")
details = blocks_after(">> Querying Job Details:", "Job Details:", 3)
attempts = blocks_after(">> Querying Attempt History:", "Attempts for Job ", 3)
for job_id, b in zip(ids, details + attempts):
    if not any(job_id in line for line in b):
        raise SystemExit(f"Live output did not match real job ID {job_id}")
if not all(any("SUCCEEDED" in line for line in b) for b in details):
    raise SystemExit("Not all live demo jobs succeeded")
if not any("HEALTHY" in line for line in worker):
    raise SystemExit("No healthy worker in captured live output")

frames = [("WORKERS · live status", ["./bin/mc workers", *worker])]
for (_, output), task in zip(jobs, ("echo", "sha256_loop", "sleep")):
    frames.append((f"SUBMIT · {task}", output))
for job_id, output in zip(ids, details):
    frames.append((f"INSPECT · {job_id}", [f"./bin/mc get {job_id}", *output]))
for job_id, output in zip(ids, attempts):
    frames.append((f"ATTEMPTS · {job_id}", [f"./bin/mc attempts {job_id}", *output]))
frames.append(("WORKERS · final capacity", ["./bin/mc workers", *final_worker]))

W, H = 1120, 660
BG, PANEL, BORDER = (8, 11, 15), (15, 19, 25), (43, 52, 61)
TEXT, MUTED, GREEN, BLUE, RED = (220, 228, 233), (130, 146, 157), (141, 166, 151), (113, 168, 160), (237, 52, 38)
fp = "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf"
fb = "/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf"
font, bold, small = ImageFont.truetype(fp, 18), ImageFont.truetype(fb, 18), ImageFont.truetype(fp, 14)

def render(label, content):
    im = Image.new("RGB", (W, H), BG); d = ImageDraw.Draw(im)
    d.rounded_rectangle((22,22,W-22,H-22), radius=18, fill=PANEL, outline=BORDER, width=2)
    d.rounded_rectangle((22,22,W-22,78), radius=18, fill=(21,26,33))
    d.rectangle((22,58,W-22,78), fill=(21,26,33))
    for x,c in ((48,RED),(72,(237,162,49)),(96,GREEN)): d.ellipse((x,43,x+12,55),fill=c)
    d.text((W-420,41),"MiniCloud · real CLI session",font=small,fill=MUTED)
    d.text((48,96),label,font=bold,fill=BLUE)
    lines=[]
    for line in content:
        lines.extend(textwrap.wrap(line,width=96,subsequent_indent="    ",replace_whitespace=False,drop_whitespace=False) or [""])
    if len(lines)>25: lines=lines[:24]+["…"]
    y=136
    for line in lines:
        color,face=TEXT,font
        if line.startswith("./bin/mc "): color,face=GREEN,bold
        elif any(x in line for x in ("SUCCEEDED","HEALTHY","COMPLETED")): color=GREEN
        elif line.startswith(("Registered Workers","Job Details:","Attempts for Job")): color,face=BLUE,bold
        d.text((48,y),line,font=face,fill=color); y+=22
    d.text((48,H-54),"Rendered from the actual output of make demo · no fixture job data",font=small,fill=MUTED)
    return im

images=[render(label,content) for label,content in frames]
OUT.parent.mkdir(parents=True,exist_ok=True)
images[0].save(OUT,save_all=True,append_images=images[1:],duration=950,loop=0,optimize=True,disposal=2)
print(f"Rendered {len(images)} frames from verified live CLI output: {OUT}")

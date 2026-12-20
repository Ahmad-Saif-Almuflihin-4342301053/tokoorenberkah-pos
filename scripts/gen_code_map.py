import os, re, glob

out = ["# CODE_MAP — Serambi POS (Auto-Generated)\n",
       "Gunakan peta baris ini sebelum membaca kode. DILARANG membaca file >500 baris secara utuh.\n"]

def line_count(path):
    with open(path, encoding="utf-8", errors="ignore") as f:
        return sum(1 for _ in f)

# 1. Go files
out.append("## 1. Backend Go (`internal/`)\n")
for path in sorted(glob.glob("internal/**/*.go", recursive=True)):
    if path.endswith("_test.go") or path.endswith(".sql.go"):
        continue
    funcs = []
    with open(path, encoding="utf-8", errors="ignore") as f:
        for i, line in enumerate(f, 1):
            m = re.match(r"^func\s+(\([^)]+\)\s+)?([A-Za-z0-9_]+)\(", line)
            if m:
                funcs.append(f"`{m.group(2)}` (L{i})")
    if funcs:
        out.append(f"- **{path}** ({line_count(path)} baris): " + ", ".join(funcs) + "\n")

# 2. Frontend JS (web/static/js/*.js)
out.append("\n## 2. Frontend JS (`web/static/js/`)\n")
for path in sorted(glob.glob("web/static/js/*.js")):
    syms = []
    with open(path, encoding="utf-8", errors="ignore") as f:
        for i, line in enumerate(f, 1):
            m = re.match(r"^\s*(?:export\s+)?(?:async\s+)?(?:function\s+([A-Za-z0-9_]+)|(?:get\s+)?([A-Za-z0-9_]+)\s*\([^)]*\)\s*\{)", line)
            if m:
                name = m.group(1) or m.group(2)
                if name not in ("if", "for", "while", "switch", "catch"):
                    syms.append(f"`{name}` (L{i})")
    out.append(f"- **{path}** ({line_count(path)} baris): " + ", ".join(syms[:120]) + ("\n" if len(syms) <= 120 else f" ... (+{len(syms)-120} lagi)\n"))

# 3. Frontend HTML (web/prototype.html — dialog & section IDs)
html_path = "web/prototype.html"
if os.path.exists(html_path):
    out.append(f"\n## 3. Frontend HTML (`{html_path}` — {line_count(html_path)} baris)\n")
    with open(html_path, encoding="utf-8", errors="ignore") as f:
        for i, line in enumerate(f, 1):
            if re.search(r"<(dialog|section|nav|aside|header)\b|x-show=\"activeTab", line):
                id_m = re.search(r'id="([^"]+)"', line)
                tab_m = re.search(r"activeTab\s*===\s*'([^']+)'", line)
                label = id_m.group(1) if id_m else (f"tab:{tab_m.group(1)}" if tab_m else line.strip()[:60])
                out.append(f"- L{i}: `{label}`\n")

with open("docs/CODE_MAP.md", "w", encoding="utf-8") as f:
    f.writelines(out)
print("Selesai -> docs/CODE_MAP.md")

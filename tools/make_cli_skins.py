#!/usr/bin/env python3
"""Generate the Codex and Claude Code skins from the verified base layout.

Both are shown the way their CLIs look: monospace captions, one accent and a
surface, with the figures in Orbitron so they stay readable at a glance.

A light surface ("Codex 白", Claude's ivory) is painted over the dark screen
background with full blocks (█): the firmware draws the status bar and the
page dots in white, so the background itself has to stay dark.

Run:  python -I make_cli_skins.py     ->  ../styles/<name>/user_config.json
"""

import copy
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from make_styles import (  # noqa: E402
    DOWN, LABELS, MONO, ROOT, UP, VALUES, chart, find, mono, outlined, pages, recolour, rule, value,
)

CANVAS_H = 266
HINT = "press for next page"


# ---- building blocks ------------------------------------------------------

def paint(x, y, w, h, color):
    """A solid rectangle made of full blocks. One block paints 15 columns and
    14 opaque rows from y+2 (its last row is translucent), so rows are laid
    every 13px and each covers the faint bottom row of the one before. The
    width is 15px per block, plus 8px when a left half block (▌) is added."""
    full, part = divmod(w, 15)
    assert part <= 8, "width %d cannot be painted exactly" % w
    rows = 1 if h <= 14 else -(-(h - 14) // 13) + 1
    glyphs = "█" * full + ("▌" if part else "")
    return [mono(glyphs, x, y + 13 * k - 2, color) for k in range(rows)]


def box(x, y, w, h, surface, name):
    """A rounded box with a dark outline: an empty bar frame — its inside is
    the screen colour — with the surface painted back 3px inside it."""
    out = [outlined("Box" + name, x, y, w, h, name)]
    if surface:
        out += paint(x + 3, y + 3, w - 6, h - 6, surface)
    return out


def chinese_city(cfg):
    """Ask the geolocation API for Chinese place names: they are set in the
    CJK-capable font and so keep the monospace look."""
    for src in cfg["custom_metrics"]["sources"]:
        src["config"]["url"] = src["config"]["url"].replace("?fields=", "?lang=zh-CN&fields=")


def theme_anchors(accent, figure, info):
    """Disabled elements that only carry colours. The pages the firmware draws
    itself (SMS, Wi-Fi QR) take their colours from the first element of each
    role, and on a light skin every real element is dark. These come first: a
    caption (labels), a large-face value (figures, and SMS text), a small
    value (info text)."""
    return [
        {"type": "fixed_text", "label": "theme: label colour", "position": {"x": 0, "y": 0},
         "font": MONO, "color": list(accent), "enable": 0},
        {"type": "text", "label": "theme: figure colour", "position": {"x": 0, "y": 0}, "font": "huge",
         "data_key": "ThemeFigure", "units_font": MONO, "color": list(figure), "enable": 0},
        {"type": "text", "label": "theme: info colour", "position": {"x": 0, "y": 0}, "font": MONO,
         "data_key": "ThemeInfo", "units_font": MONO, "color": list(info), "enable": 0},
    ]


def line(label, y, color, x=10):
    return mono(label, x, y, color)


def pair(key, label, y, color, dim, units="", x=120):
    """A caption and a right-set Orbitron value on one line."""
    return [line(label, y + 2, dim), value(key, x, y, "reg", color, units=units, align="center")]


def two(key_a, label_a, key_b, label_b, y, color, dim, units_a="", xa=10, xb=92):
    """Two stats side by side, caption over value."""
    return [line(label_a, y, dim, xa), line(label_b, y, dim, xb),
            value(key_a, xa, y + 14, "reg", color, units=units_a), value(key_b, xb, y + 14, "reg", color)]


# ---- pages the two skins share -------------------------------------------

def net_page(header, c):
    text, dim = c["text"], c["dim"]
    return header + [
        line("public ip", 30, dim), value("PUBLIC_IP", 10, 45, MONO, text),
        line("location", 70, dim), value("IP_Country", 156, 70, MONO, dim, align="center"),
        value("IP_City", 10, 84, "unit", text),
        line("[ping_site0]", 108, dim),
        value("Ping0", 10, 122, "big", text, units="ms"),
        value("Ping0Rate", 148, 132, MONO, dim, units="%", units_font=MONO, align="center"),
        line("[ping_site1]", 154, dim),
        value("Ping1", 10, 168, "big", text, units="ms"),
        value("Ping1Rate", 148, 178, MONO, dim, units="%", units_font=MONO, align="center"),
        rule(10, 200, c["rule"], "rule"),
        *pair("WiFiClientsCount", "wifi", 208, text, dim, x=140),
        *pair("DHCPClientsCount", "dhcp", 230, text, dim, x=140),
    ]


def cell_page(header, c):
    text, dim = c["text"], c["dim"]
    return header + [
        line("network", 30, dim), value("ModemNetworkInfo", 10, 45, MONO, text),
        line("carrier", 70, dim), value("ISPName", 10, 84, "unit", text),
        rule(10, 108, c["rule"], "rule"),
        line("modem", 118, dim), value("ModemModel", 10, 133, MONO, text),
        line("wan", 156, dim), value("NetworkModeLabel", 10, 171, MONO, text),
        line("sim", 194, dim), value("SimState", 10, 209, MONO, text),
        line(HINT, 244, dim),
    ]


def sys_page(header, c):
    """Charts each under their caption. A lowercase caption reaches from
    y+7 to y+19, so a chart may not start until 22px below its caption."""
    text, dim, fills = c["text"], c["dim"], c["fills"]
    return header + [
        line("cpu", 26, dim),
        chart("cpu_bars", "CpuUsages", 10, 48, 155, 28, fills["cpu"], "CPU cores"),
        line("memory", 82, dim),
        chart("hbar", "MemUsagePercent", 10, 104, 155, 20, fills["mem"], "Memory",
              label_data_key="MemUsage", units="GB"),
        line("storage", 130, dim),
        chart("disk_bars", None, 10, 152, 155, 20, fills["disk"], "Storage"),
        rule(10, 182, c["rule"], "rule"),
        *two("BoardTemperature", "temp", "FanRPM", "fan", 190, text, dim, units_a=" °C"),
        line("uptime", 228, dim), value("Uptime", 10, 244, MONO, text),
    ]


def battery_bar(cfg, y, color):
    return dict(find(cfg, "page4", "Battery"), position={"x": 10, "y": y},
                size={"width": 155, "height": 22}, color=list(color))


def power_rows(c, y=140):
    """Voltage, power and DC rows, then the OS version and the serial number
    on single lines of their own, where a long version still fits."""
    text, dim = c["text"], c["dim"]
    return [
        *pair("BatteryVoltage", "volts", y, text, dim, units=" V", x=118),
        *pair("BatteryWattage", "watts", y + 22, text, dim, units=" W", x=118),
        *pair("DCVoltage", "dc in", y + 44, text, dim, units=" V", x=118),
        line("os", y + 66, dim), value("OSVersion", 34, y + 66, MONO, dim),
        line("sn", y + 80, dim), value("SN", 34, y + 80, MONO, dim),
    ]


def framed(cfg, c):
    """Start every page with the theme anchors and, on a light skin, the
    painted surface; everything else is drawn on top of it."""
    def page(items):
        surface = paint(0, 0, 172, CANVAS_H, c["surface"]) if c["surface"] else []
        return c["anchors"] + surface + items
    return page


# ---- the skins ------------------------------------------------------------

def codex(base, light):
    """Codex: monochrome and quiet — the composer box, a › prompt and a dim
    hint line, the way the CLI looks."""
    bg, white = (13, 13, 13), (255, 255, 255)
    if light:
        c = dict(surface=white, text=bg, dim=(107, 107, 107), rule=(185, 185, 185),
                 fills=dict(cpu=(228, 228, 228), mem=(175, 175, 175), disk=(212, 212, 212), batt=(228, 228, 228)),
                 anchors=theme_anchors(white, white, white))
    else:
        c = dict(surface=None, text=(242, 242, 242), dim=(122, 122, 122), rule=(60, 60, 60),
                 fills=dict(cpu=(235, 235, 235), mem=(170, 170, 170), disk=(110, 110, 110), batt=(242, 242, 242)),
                 anchors=[])
    cfg = copy.deepcopy(base)
    chinese_city(cfg)
    cfg["display_template"]["bg_color"] = list(bg)
    # Only the GPS page keeps the base elements; it stays on the dark background.
    recolour(cfg, {LABELS: (160, 160, 160), VALUES: white, DOWN: white, UP: white})
    text, dim, line_c = c["text"], c["dim"], c["rule"]
    page = framed(cfg, c)

    def header():
        return [mono("codex", 10, 4, text), rule(10, 22, line_c, "rule")]

    def composer(key, font, units=""):
        """The input box, holding one value behind a › prompt set on the
        figure's middle line."""
        return box(8, 28, 156, 46, c["surface"], key) + [
            mono("›", 14, 41 if font == "big" else 45, dim),
            value(key, 24, 33, font, text, units=units),
        ]

    pages(cfg)["page0"] = page(header() + composer("WanDOWN", "big", "Mbps") + [
        rule(10, 82, line_c, "rule"),
        *pair("WanUP", "upload", 92, text, dim, units="Mbps", x=104),
        rule(10, 118, line_c, "rule"),
        line("data used (gb)", 126, dim),
        *pair("DailyDataUsage", "today", 140, text, dim),
        *pair("MonthlyDataUsage", "month", 162, text, dim),
        rule(10, 188, line_c, "rule"),
        *two("Ping0", "ping", "RemainingTime", "left", 198, text, dim, units_a="ms"),
        line(HINT, 244, dim),
    ])
    pages(cfg)["page1"] = page(net_page(header(), c))
    pages(cfg)["page2"] = page(cell_page(header(), c))
    pages(cfg)["page3"] = page(sys_page(header(), c))
    pages(cfg)["page4"] = page(header() + composer("RemainingTime", "huge") + [
        line("battery", 84, dim),
        battery_bar(cfg, 108, c["fills"]["batt"]),
        *power_rows(c),
        line(HINT, 244, dim),
    ])
    return cfg


def claude(base, light):
    """Claude Code: warm charcoal or ivory, cream text, and one terracotta
    accent on the prompt mark, the brand dot and the meters."""
    bg, orange, ivory = (30, 29, 26), (217, 119, 87), (240, 238, 230)
    if light:
        c = dict(surface=ivory, text=(25, 25, 25), dim=(98, 94, 85), rule=(203, 199, 189),
                 anchors=theme_anchors(ivory, orange, ivory))
    else:
        c = dict(surface=None, text=(245, 244, 239), dim=(168, 162, 151), rule=(74, 71, 66), anchors=[])
    c["fills"] = dict(cpu=orange, mem=orange, disk=(150, 144, 132), batt=orange)
    cfg = copy.deepcopy(base)
    chinese_city(cfg)
    cfg["display_template"]["bg_color"] = list(bg)
    recolour(cfg, {LABELS: c["dim"], VALUES: c["text"], DOWN: orange, UP: orange})
    text, dim, line_c = c["text"], c["dim"], c["rule"]
    page = framed(cfg, c)

    def header():
        return [mono("●", 10, 4, orange), mono("claude code", 27, 4, text), rule(10, 22, line_c, "rule")]

    def prompt(key, y, font, units="", park_unit=False):
        """A value behind the orange prompt mark."""
        hero = value(key, 24, y, font, text, units=units)
        if park_unit:
            # The firmware always appends "Mbps" to a speed; at 34px the
            # widest value and its unit would run past the panel, so the unit
            # is parked off-canvas and the caption names it.
            hero["units_dy"] = 400
        return [mono(">", 11, y + (13 if font == "huge" else 7), orange), hero]

    speed = prompt("WanDOWN", 40, "huge", park_unit=True)
    pages(cfg)["page0"] = page(header() + [
        line("download mbps", 28, dim),
        *speed,
        rule(10, 84, line_c, "rule"),
        *pair("WanUP", "upload", 94, text, dim, units="Mbps", x=104),
        rule(10, 120, line_c, "rule"),
        line("data used (gb)", 128, dim),
        *pair("DailyDataUsage", "today", 142, text, dim),
        *pair("MonthlyDataUsage", "month", 164, text, dim),
        *box(8, 194, 156, 46, c["surface"], "stats"),
        line("ping", 203, dim, 18), line("left", 203, dim, 88),
        value("Ping0", 18, 217, "reg", text, units="ms"), value("RemainingTime", 88, 217, "reg", text),
        line(HINT, 246, dim),
    ])
    pages(cfg)["page1"] = page(net_page(header(), c))
    pages(cfg)["page2"] = page(cell_page(header(), c))
    pages(cfg)["page3"] = page(sys_page(header(), c))
    pages(cfg)["page4"] = page(header() + prompt("RemainingTime", 30, "huge") + [
        rule(10, 82, line_c, "rule"),
        line("battery", 90, dim),
        battery_bar(cfg, 112, orange),
        *power_rows(c),
        line(HINT, 244, dim),
    ])
    return cfg


STYLES = [
    ("codex-light", lambda b: codex(b, True)),
    ("codex-dark", lambda b: codex(b, False)),
    ("claude-light", lambda b: claude(b, True)),
    ("claude-dark", lambda b: claude(b, False)),
]


def main():
    with open(os.path.join(ROOT, "user_config.json"), encoding="utf-8") as f:
        base = json.load(f)
    for name, build in STYLES:
        cfg = build(base)
        out_dir = os.path.join(ROOT, "styles", name)
        os.makedirs(out_dir, exist_ok=True)
        out = os.path.join(out_dir, "user_config.json")
        with open(out, "w", encoding="utf-8", newline="\n") as f:
            json.dump(cfg, f, ensure_ascii=False, indent=2)
            f.write("\n")
        counts = {p: len(els) for p, els in pages(cfg).items()}
        print("%-13s %s  %s" % (name, counts, os.path.relpath(out, ROOT)))


if __name__ == "__main__":
    main()

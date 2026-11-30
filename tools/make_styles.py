#!/usr/bin/env python3
"""Derive the flashier screen styles from the verified base layout.

Every style starts as a copy of ../user_config.json — positions already checked
with p2render — and then recolours each element by the role its colour plays
in the base, and adds decoration built from the firmware's own assets.

Run:  python -I make_styles.py     ->  ../styles/<id>/user_config.json
"""

import copy
import json
import os

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)

# The six colours of the base layout and what each one means there.
LABELS = (140, 160, 174)   # titles, captions, tinted icons
VALUES = (242, 246, 248)   # numbers and other values
DOWN = (54, 197, 240)      # download speed, CPU bars, network mode
UP = (84, 214, 160)        # upload speed, memory bar, battery bar
STORAGE = (99, 132, 168)   # storage bars
RULE = (36, 51, 61)        # dividers


# ---- element constructors ------------------------------------------------

def icon(name, x, y, color, label, size=None):
    e = {"type": "icon", "label": label, "icon_path": "assets/svg/%s.svg" % name,
         "position": {"x": x, "y": y}, "color": list(color), "enable": 1}
    if size:
        e["size"] = {"width": size[0], "height": size[1]}
    return e


def rule(x, y, color, label, width=152):
    return icon("hline", x, y, color, label, (width, 1))


def caption(text, x, y, color, font="tiny"):
    return {"type": "fixed_text", "label": text, "position": {"x": x, "y": y},
            "font": font, "color": list(color), "enable": 1}


def value(key, x, y, font, color, units="", align=None, extra=None, units_font="tiny"):
    e = {"type": "text", "label": key, "position": {"x": x, "y": y}, "font": font,
         "color": list(color), "data_key": key, "units_font": units_font, "enable": 1}
    if units:
        e["units"] = units
    if align:
        e["align"] = align
    if extra:
        e.update(extra)
    return e


def outlined(key, x, y, w, h, label):
    """An empty bar chart: the firmware draws only its rounded outline."""
    return {"type": "hbar", "label": label, "position": {"x": x, "y": y},
            "data_key": key, "size": {"width": w, "height": h}, "enable": 1}


# ---- edits on a copied layout --------------------------------------------

def pages(cfg):
    return cfg["display_template"]["elements"]


def recolour(cfg, table):
    for els in pages(cfg).values():
        for e in els:
            c = e.get("color")
            if c and tuple(c) in table:
                e["color"] = list(table[tuple(c)])


def replace_dividers(cfg, band):
    """Swap every divider for what band(x, y) returns."""
    for name, els in pages(cfg).items():
        out = []
        for e in els:
            if e["type"] == "icon" and e["icon_path"].endswith("hline.svg") and e["label"] == "Divider":
                out.extend(band(e["position"]["x"], e["position"]["y"]))
            else:
                out.append(e)
        pages(cfg)[name] = out


def split_rule(x, y, dim, accent):
    """A short accent segment that runs on into a dim line."""
    return [rule(x, y, accent, "rule accent", 36), rule(x + 36, y, dim, "rule", 116)]


def colour_hero_time(cfg, color):
    """The big remaining-time figure takes the style's second accent."""
    find(cfg, "page4", "Remaining")["color"] = list(color)


def under(cfg, page, label, new):
    """Insert decoration so it is drawn before the element called label."""
    els = pages(cfg)[page]
    i = next(k for k, e in enumerate(els) if e.get("label") == label)
    els[i:i] = new


def find(cfg, page, label):
    return next(e for e in pages(cfg)[page] if e.get("label") == label)


PARK_UNIT = {"units_dy": 400}


def park_unit(cfg, page, label, unit_caption):
    """Hide the unit a speed always carries and name it in the caption instead.
    The firmware appends 'Mbps' to every speed whatever the config says, and
    only draws text that lands on the page, so a units_dy far below the page
    removes it."""
    find(cfg, page, label).update(PARK_UNIT)
    cap = next(e for e in pages(cfg)[page]
               if e["type"] == "fixed_text" and e["position"]["y"] == 23)
    cap["label"] = unit_caption


def giant_speed(cfg, page, label, unit_caption):
    """Make a speed the 48px hero. It starts flush left: the widest value the
    firmware produces ('1e+03' above 999 Mbps) is 153px, and the page offers
    155. The direction arrow moves to the end of the caption."""
    park_unit(cfg, page, label, unit_caption)
    hero = find(cfg, page, label)
    hero["font"] = "gigantic"
    hero["position"] = {"x": 10, "y": 32}
    arrow = next(e for e in pages(cfg)[page]
                 if e["type"] == "icon" and e["icon_path"].endswith("_trig.svg"))
    arrow["position"] = {"x": 140, "y": 26}


# ---- the styles -----------------------------------------------------------

CONTENT_PAGES = ("page0", "page1", "page2", "page3", "page4")


def neon(base):
    """霓虹赛博: cyan and magenta on indigo, gradient rules, giant speed."""
    cfg = copy.deepcopy(base)
    cyan, magenta, violet = (0, 229, 255), (255, 46, 151), (138, 63, 252)
    cfg["display_template"]["bg_color"] = [10, 4, 22]
    recolour(cfg, {
        LABELS: (160, 139, 224), VALUES: (246, 242, 255),
        DOWN: cyan, UP: magenta, STORAGE: violet,
    })
    replace_dividers(cfg, lambda x, y: [
        rule(x, y, cyan, "rule"), rule(x, y + 1, (124, 58, 237), "rule"), rule(x, y + 2, magenta, "rule")])
    giant_speed(cfg, "page0", "WAN Speed Down", "DOWNLOAD MBPS")
    colour_hero_time(cfg, magenta)
    # A dim brand mark in the free top-right corner: 21px tall, so it clears
    # the CPU chart, which starts at y=22 on the system page.
    for page in CONTENT_PAGES:
        pages(cfg)[page].insert(1, icon("logoLarge", 144, 0, (44, 26, 88), "logo", (18, 21)))
    return cfg


def synthwave(base):
    """合成波落日: a striped sun beside the speed, sunset-gradient rules."""
    cfg = copy.deepcopy(base)
    bg = (13, 2, 33)
    amber, pink = (255, 176, 32), (255, 37, 165)
    cfg["display_template"]["bg_color"] = list(bg)
    recolour(cfg, {
        LABELS: (190, 140, 235), VALUES: (255, 240, 245),
        DOWN: amber, UP: pink, STORAGE: (140, 60, 255),
    })
    replace_dividers(cfg, lambda x, y: [
        rule(x, y + i, c, "rule") for i, c in enumerate(
            [(255, 211, 25), (255, 122, 40), (255, 60, 110), (214, 40, 150), (140, 30, 255)])])
    giant_speed(cfg, "page0", "WAN Speed Down", "DOWNLOAD MBPS")
    colour_hero_time(cfg, pink)
    # The sun: a disc stacked three times (one layer is too dim), with the
    # classic gaps cut across its lower half. It sits between the caption
    # (ink to y=35) and the upload row (ink from y=88), so the digits run
    # across its left edge.
    sun = [icon("dotSolid", 112, 37, (255, 70, 40), "sun", (50, 50)) for _ in range(3)]
    slits = [rule(112, y, bg, "sun gap", 50) for y in (70, 71, 78, 79, 80)]
    under(cfg, "page0", "DOWNLOAD MBPS", sun + slits)
    return cfg


def hud(base):
    """琥珀仪表: one amber accent on graphite, outlined cards, live power graph."""
    cfg = copy.deepcopy(base)
    dim, amber, white, grey = (44, 48, 54), (255, 176, 32), (255, 255, 255), (126, 138, 150)
    cfg["display_template"]["bg_color"] = [11, 13, 16]
    recolour(cfg, {
        LABELS: grey, VALUES: white,
        DOWN: amber, UP: amber, STORAGE: (230, 234, 238),
    })
    replace_dividers(cfg, lambda x, y: split_rule(x, y, dim, amber))
    # The speed sits in a card. Its unit is named in the caption so that the
    # widest value still clears the card's right edge.
    park_unit(cfg, "page0", "WAN Speed Down", "DOWNLOAD MBPS")
    under(cfg, "page0", "DOWNLOAD MBPS", [outlined("CardSpeed", 4, 19, 164, 62, "speed card")])
    # The power page trades its three voltage rows for the live wattage curve.
    # The curve's colours are the firmware's own (green while discharging).
    battery = dict(find(cfg, "page4", "Battery"), position={"x": 10, "y": 124})
    pages(cfg)["page4"] = [
        caption("POWER", 10, 3, grey),
        outlined("CardTime", 4, 19, 164, 78, "time card"),
        caption("TIME LEFT", 10, 25, grey),
        value("RemainingTime", 10, 41, "gigantic", white),
        caption("BATTERY", 10, 108, grey),
        battery,
        *split_rule(10, 160, dim, amber),
        caption("POWER HISTORY", 10, 170, grey),
        {"type": "graph", "label": "wattage", "position": {"x": 10, "y": 188},
         "size": {"width": 152, "height": 44},
         "graph_config": {"graph_type": "power", "time_frame_mins": 15}, "enable": 1},
        value("BatteryVoltage", 10, 240, "unit", white, units=" V"),
        value("BatteryWattage", 130, 240, "unit", white, units=" W", align="center"),
    ]
    return cfg


def acid(base):
    """酸性极简: black, white and one acid green, nothing else."""
    cfg = copy.deepcopy(base)
    lime, white = (200, 255, 0), (255, 255, 255)
    cfg["display_template"]["bg_color"] = [0, 0, 0]
    recolour(cfg, {
        LABELS: (112, 120, 128), VALUES: white,
        DOWN: lime, UP: white, STORAGE: (60, 64, 68), RULE: (34, 38, 42),
    })
    # Both meters take the accent; only the upload figure stays white.
    for els in pages(cfg).values():
        for e in els:
            if e["type"] == "hbar":
                e["color"] = list(lime)
    # A two-pixel accent under every title: lines do not thicken, so it is two.
    for page in CONTENT_PAGES:
        pages(cfg)[page][1:1] = [rule(10, 18, lime, "title accent", 28), rule(10, 19, lime, "title accent", 28)]
    return cfg


# ---- Matrix: its own layout -----------------------------------------------

# The firmware's only monospace face (Noto Sans Mono CJK, 15px): 8px letters
# and digits, ink from y+4 to y+16. Data that may contain Chinese must not
# name it directly (the firmware then looks for "unit_cjk_cjk" and drops the
# element); such values use "unit", which falls back to this face.
MONO = "unit_cjk"

MATRIX_BG = (0, 10, 2)
MATRIX_GREEN = (0, 255, 65)
MATRIX_PALE = (150, 255, 180)
MATRIX_DIM = (0, 150, 60)
MATRIX_RAIN = (0, 90, 36)

# Content starts here so the left margin (x 0..18) is free for the rain.
MX = 22

# One rain column per tuple: (x, top, glyphs, bright head glyph).
RAIN_LONG = (1, 2, "7F0A3E91C4D2B6058136", "9")
RAIN_SHORT = (10, 8, "A39E5C0B7F21D4806E5", "F")


def mono(text, x, y, color):
    """Fixed text in the monospace face: prompts, captions, ASCII rules."""
    return caption(text, x, y, color, MONO)


def dashes(y):
    """A rule drawn as a row of hyphens, the way a terminal would."""
    return mono("-----------------", MX, y, MATRIX_DIM)


def term_row(key, label, y, color, units="", x=MX, align=None):
    """A caption and its value on one line. The value is Orbitron 18px, whose
    ink runs from y+6 to y+18; the caption sits 2px lower to line up with it."""
    out = [value(key, x, y, "reg", color, units=units, align=align)]
    if label:
        out.insert(0, mono(label, MX, y + 2, MATRIX_DIM))
    return out


def rain(columns):
    """The digital rain, frozen: columns of dim glyphs down the left margin,
    each ending in one bright glyph."""
    out = []
    for x, top, glyphs, head in columns:
        out.append({"type": "vtext", "label": glyphs, "position": {"x": x, "y": top},
                    "font": MONO, "color": list(MATRIX_RAIN),
                    "size": {"width": 8, "height": 12}, "enable": 1})
        out.append(mono(head, x, top + 12 * len(glyphs), MATRIX_GREEN))
    return out


def chart(kind, key, x, y, w, h, color, label, **extra):
    e = {"type": kind, "label": label, "position": {"x": x, "y": y},
         "size": {"width": w, "height": h}, "enable": 1}
    if key:
        e["data_key"] = key
    if color:
        e["color"] = list(color)
    e.update(extra)
    return e


def matrix(base):
    """黑客帝国: green on black, the monospace face everywhere, terminal-style
    captions, and a frozen digital rain down the left margin."""
    cfg = copy.deepcopy(base)
    green, pale, dim = MATRIX_GREEN, MATRIX_PALE, MATRIX_DIM
    cfg["display_template"]["bg_color"] = list(MATRIX_BG)
    # Chinese place names sit better among these glyphs, and the city is set
    # in the CJK-capable font, so ask the API for them.
    for src in cfg["custom_metrics"]["sources"]:
        src["config"]["url"] = src["config"]["url"].replace("?fields=", "?lang=zh-CN&fields=")
    # Only the GPS page is kept from the base layout; it has no rain and so
    # keeps its own margins.
    recolour(cfg, {LABELS: dim, VALUES: pale, DOWN: green, UP: green})

    # The country tag leads the monospace values so the pages the firmware
    # draws itself (SMS, Wi-Fi QR) take their info colour from it, not from
    # the rain, which would otherwise be the first small text in the template.
    pages(cfg)["page0"] = [
        mono("pcat:~$ traffic_", MX, 3, green),
        value("IP_Country", 156, 3, MONO, pale, align="center"),
        mono("down_mb/s", MX, 24, dim),
        value("WanDOWN", MX, 38, "huge", green, units="Mbps"),
        *term_row("WanUP", "up", 78, pale, units="Mbps", x=104, align="center"),
        dashes(104),
        mono("data_gb", MX, 114, dim),
        *term_row("DailyDataUsage", "today", 132, pale, x=112, align="center"),
        *term_row("MonthlyDataUsage", "month", 156, pale, x=112, align="center"),
        dashes(180),
        mono("ping_ms", MX, 204, dim), mono("left", 92, 204, dim),
        value("Ping0", MX, 220, "reg", green, units="ms"),
        value("RemainingTime", 92, 220, "reg", green),
        *rain([RAIN_LONG, RAIN_SHORT]),
    ]
    pages(cfg)["page1"] = [
        mono("pcat:~$ net_", MX, 2, green),
        mono("public_ip", MX, 21, dim),
        value("PUBLIC_IP", MX, 37, MONO, green),
        mono("location", MX, 63, dim),
        value("IP_Country", 156, 63, MONO, dim, align="center"),
        value("IP_City", MX, 77, "unit", green),
        mono("[ping_site0]", MX, 108, dim),
        value("Ping0", MX, 124, "big", green, units="ms"),
        value("Ping0Rate", 148, 134, MONO, dim, units="%", units_font=MONO, align="center"),
        mono("[ping_site1]", MX, 160, dim),
        value("Ping1", MX, 176, "big", green, units="ms"),
        value("Ping1Rate", 148, 186, MONO, dim, units="%", units_font=MONO, align="center"),
        dashes(208),
        *term_row("WiFiClientsCount", "wifi", 224, pale, x=140, align="center"),
        *term_row("DHCPClientsCount", "dhcp", 244, pale, x=140, align="center"),
        *rain([RAIN_LONG, RAIN_SHORT]),
    ]
    pages(cfg)["page2"] = [
        mono("pcat:~$ cell_", MX, 3, green),
        mono("network", MX, 24, dim), value("ModemNetworkInfo", MX, 38, MONO, green),
        mono("carrier", MX, 70, dim), value("ISPName", MX, 84, "unit", pale),
        dashes(110),
        mono("modem", MX, 124, dim), value("ModemModel", MX, 138, MONO, pale),
        mono("wan", MX, 166, dim), value("NetworkModeLabel", MX, 180, MONO, pale),
        mono("sim", MX, 208, dim), value("SimState", MX, 222, MONO, pale),
        *rain([RAIN_LONG, RAIN_SHORT]),
    ]
    # Charts are 123 wide: at that width three storage bars still fit their
    # names in the smallest face.
    pages(cfg)["page3"] = [
        mono("pcat:~$ sys_", MX, 3, green),
        icon("cpu", MX, 36, dim, "cpu", (16, 16)),
        chart("cpu_bars", "CpuUsages", 42, 22, 123, 44, green, "CPU cores"),
        icon("mem", MX, 79, dim, "mem", (16, 16)),
        chart("hbar", "MemUsagePercent", 42, 76, 123, 22, green, "Memory",
              label_data_key="MemUsage", units="GB"),
        icon("disk", MX, 113, dim, "disk", (16, 16)),
        chart("disk_bars", None, 42, 110, 123, 22, (0, 130, 52), "Storage"),
        dashes(148),
        mono("temp", MX, 164, dim), mono("fan_rpm", 96, 164, dim),
        value("BoardTemperature", MX, 180, "reg", green, units=" °C"),
        value("FanRPM", 96, 180, "reg", green),
        mono("uptime", MX, 212, dim),
        value("Uptime", MX, 230, MONO, pale),
        *rain([RAIN_LONG, RAIN_SHORT]),
    ]
    battery = dict(find(cfg, "page4", "Battery"), position={"x": MX, "y": 126},
                   size={"width": 143, "height": 22}, color=list(green))
    pages(cfg)["page4"] = [
        mono("pcat:~$ power_", MX, 3, green),
        mono("batt_left", MX, 24, dim),
        value("RemainingTime", MX, 38, "huge", green),
        dashes(96),
        mono("battery", MX, 104, dim),
        battery,
        *term_row("BatteryVoltage", "volts", 160, pale, units=" V", x=118, align="center"),
        *term_row("BatteryWattage", "watts", 184, pale, units=" W", x=118, align="center"),
        *term_row("DCVoltage", "dc_in", 208, pale, units=" V", x=118, align="center"),
        mono("os", MX, 230, dim), value("OSVersion", 46, 230, MONO, dim),
        mono("sn", MX, 246, dim), value("SN", 46, 246, MONO, dim),
        *rain([RAIN_LONG, RAIN_SHORT]),
    ]
    return cfg


STYLES = [("neon", neon), ("synthwave", synthwave), ("hud", hud), ("acid", acid), ("matrix", matrix)]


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
        print("%-10s %s  %s" % (name, counts, os.path.relpath(out, ROOT)))


if __name__ == "__main__":
    main()

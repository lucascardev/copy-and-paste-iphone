#!/usr/bin/env python3
"""
Generate Apple Shortcuts (.shortcut binary plist) files pre-configured with
any user's Tailscale IP or MagicDNS hostname.

Note on iOS 15+:
  Apple requires .shortcut files to be cryptographically signed before iOS will
  import them directly. After generating the files here, sign them on macOS:
    shortcuts sign --mode anyone --input out/Send_Clipboard_to_PC.shortcut \
      --output out/Send_Clipboard_to_PC_signed.shortcut
  Or create the 4 shortcuts once on your iPhone with an "Import Question" on the
  URL field and share their iCloud links on the docs website.

Usage:
  python3 tools/generate_shortcuts.py                        # auto-detects Tailscale IP
  python3 tools/generate_shortcuts.py --host 100.64.0.10     # custom Tailscale IP / MagicDNS
  python3 tools/generate_shortcuts.py --host my-pc --port 8787 --out dist/shortcuts
"""

import argparse
import plistlib
import subprocess
import uuid
from pathlib import Path


def detect_tailscale_host() -> str:
    try:
        out = subprocess.check_output(["tailscale", "ip", "-4"], text=True, timeout=3).strip()
        if out:
            return out.splitlines()[0].strip()
    except Exception:
        pass
    return "100.x.y.z"


def token_attachment(output_uuid: str, output_name: str, coerce_class: str | None = None) -> dict:
    value: dict = {
        "OutputName": output_name,
        "OutputUUID": output_uuid,
        "Type": "ActionOutput",
    }
    if coerce_class:
        value["Aggrandizements"] = [
            {
                "CoercionItemClass": coerce_class,
                "Type": "WFCoercionVariableAggrandizement",
            }
        ]
    return {
        "Value": value,
        "WFSerializationType": "WFTextTokenAttachment",
    }


def make_workflow(name: str, actions: list[dict], color: int, glyph: int, url_action_index: int) -> dict:
    return {
        "WFWorkflowActions": actions,
        "WFWorkflowClientVersion": "2302.0.4",
        "WFWorkflowHasOutputFallback": False,
        "WFWorkflowHasShortcutInputVariables": False,
        "WFWorkflowIcon": {
            "WFWorkflowIconGlyphNumber": glyph,
            "WFWorkflowIconStartColor": color,
        },
        "WFWorkflowImportQuestions": [
            {
                "ActionIndex": url_action_index,
                "Category": "Parameter",
                "DefaultValue": "",
                "ParameterKey": "WFURL",
                "Text": "Enter your PC's Tailscale URL (e.g. http://100.x.y.z:8787/clip):",
            }
        ],
        "WFWorkflowInputContentItemClasses": [
            "WFAppContentItem",
            "WFGenericFileContentItem",
            "WFImageContentItem",
            "WFStringContentItem",
            "WFURLContentItem",
        ],
        "WFWorkflowMinimumClientVersion": 900,
        "WFWorkflowMinimumClientVersionString": "900",
        "WFWorkflowOutputContentItemClasses": [],
        "WFWorkflowTypes": ["NCWidget", "WatchKit"],
    }


def build_all(endpoint: str) -> dict[str, dict]:
    u_clip = str(uuid.uuid4()).upper()
    u_get1 = str(uuid.uuid4()).upper()
    u_get2 = str(uuid.uuid4()).upper()
    u_file = str(uuid.uuid4()).upper()

    return {
        "Send_Clipboard_to_PC.shortcut": make_workflow(
            name="Send Clipboard to PC",
            color=4292093695,  # Orange
            glyph=59771,
            url_action_index=1,
            actions=[
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.getclipboard",
                    "WFWorkflowActionParameters": {"UUID": u_clip},
                },
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.downloadurl",
                    "WFWorkflowActionParameters": {
                        "WFHTTPBodyType": "File",
                        "WFHTTPMethod": "POST",
                        "WFRequestVariable": token_attachment(u_clip, "Clipboard", coerce_class="WFStringContentItem"),
                        "WFURL": endpoint,
                    },
                },
            ],
        ),
        "Get_Clipboard_From_PC.shortcut": make_workflow(
            name="Get Clipboard From PC",
            color=4282601983,  # Green
            glyph=59722,
            url_action_index=0,
            actions=[
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.downloadurl",
                    "WFWorkflowActionParameters": {
                        "UUID": u_get1,
                        "WFHTTPMethod": "GET",
                        "WFURL": endpoint,
                    },
                },
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.setclipboard",
                    "WFWorkflowActionParameters": {
                        "WFInput": token_attachment(u_get1, "Contents of URL"),
                    },
                },
            ],
        ),
        "Save_File_From_PC.shortcut": make_workflow(
            name="Save File From PC",
            color=4282601983,  # Green
            glyph=59493,
            url_action_index=0,
            actions=[
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.downloadurl",
                    "WFWorkflowActionParameters": {
                        "UUID": u_get2,
                        "WFHTTPMethod": "GET",
                        "WFURL": endpoint,
                    },
                },
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.documentpicker.save",
                    "WFWorkflowActionParameters": {
                        "WFInput": token_attachment(u_get2, "Contents of URL"),
                    },
                },
            ],
        ),
        "Send_File_to_PC.shortcut": make_workflow(
            name="Send File to PC",
            color=4282601983,  # Green
            glyph=59493,
            url_action_index=1,
            actions=[
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.file.select",
                    "WFWorkflowActionParameters": {"UUID": u_file},
                },
                {
                    "WFWorkflowActionIdentifier": "is.workflow.actions.downloadurl",
                    "WFWorkflowActionParameters": {
                        "WFHTTPBodyType": "File",
                        "WFHTTPMethod": "POST",
                        "WFRequestVariable": token_attachment(u_file, "File"),
                        "WFURL": endpoint,
                    },
                },
            ],
        ),
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Generate Apple .shortcut files for Tailscale Clipboard Sync.")
    parser.add_argument("--host", default=None, help="Tailscale IP or MagicDNS hostname (default: auto-detect)")
    parser.add_argument("--port", type=int, default=8787, help="Server port (default: 8787)")
    parser.add_argument("--out", default="dist/shortcuts", help="Output directory (default: dist/shortcuts)")
    args = parser.parse_args()

    host = args.host or detect_tailscale_host()
    endpoint = f"http://{host}:{args.port}/clip"
    out_dir = Path(args.out)
    out_dir.mkdir(parents=True, exist_ok=True)

    workflows = build_all(endpoint)
    for filename, data in workflows.items():
        target = out_dir / filename
        with target.open("wb") as f:
            plistlib.dump(data, f, fmt=plistlib.FMT_BINARY)
        print(f"Generated: {target}  ->  {endpoint}")

    print("\nNote (iOS 15+): Sign on macOS before importing directly on iPhone:")
    print(f"  for f in {out_dir}/*.shortcut; do shortcuts sign --mode anyone -i \"$f\" -o \"${{f%.shortcut}}_signed.shortcut\"; done")


if __name__ == "__main__":
    main()

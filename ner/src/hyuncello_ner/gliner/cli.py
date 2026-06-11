"""GLiNER zero-shot NER — CLI entry point.

Usage:
  gliner-cli "김유현은 AROBOT 팀장이다"
  gliner-cli -f json "박시형은 비전 리드이다" --labels person,organization,tech,concept --threshold 0.5
  echo "text" | gliner-cli

Symmetric with kiwi-cli: one-shot execution for debugging / scripting.
"""

from __future__ import annotations

import argparse
import json
import sys
import time
from typing import List

from hyuncello_ner.models import Entity, PredictResult


def _parse_labels(raw: str) -> List[str]:
    return [l.strip() for l in raw.split(",") if l.strip()]


def main() -> None:
    """Entry point: gliner-cli"""
    parser = argparse.ArgumentParser(prog="gliner-cli", description="GLiNER Zero-Shot NER CLI")
    parser.add_argument("text", nargs="?", help="Text to analyze (reads from stdin if omitted)")
    parser.add_argument("--format", "-f", choices=["text", "json", "tsv"], default="text",
                        help="Output format")
    parser.add_argument("--labels", "-l", default="person,organization,tech,concept",
                        help="Comma-separated entity labels (default: person,organization,tech,concept)")
    parser.add_argument("--threshold", "-t", type=float, default=0.5,
                        help="Confidence threshold (default: 0.5)")
    parser.add_argument("--model", "-m", default="urchade/gliner_small",
                        help="Model name (default: urchade/gliner_small)")
    args = parser.parse_args()

    # Resolve input text
    if args.text:
        text = args.text
    elif not sys.stdin.isatty():
        text = sys.stdin.read().strip()
    else:
        parser.print_help()
        sys.exit(1)

    if not text:
        sys.exit(0)

    labels = _parse_labels(args.labels)

    # Load model
    from gliner import GLiNER

    sys.stderr.write(f"[gliner-cli] Loading model: {args.model}…\n")
    sys.stderr.flush()
    t0 = time.monotonic()
    model = GLiNER.from_pretrained(args.model)
    load_ms = (time.monotonic() - t0) * 1000
    sys.stderr.write(f"[gliner-cli] Model loaded in {load_ms:.0f}ms\n")
    sys.stderr.flush()

    # Inference
    t0 = time.monotonic()
    raw = model.predict_entities(text, labels, flat_ner=True, threshold=args.threshold)
    infer_ms = (time.monotonic() - t0) * 1000

    entities = [
        Entity(
            text=e.get("text", ""),
            label=e.get("label", ""),
            score=e.get("score", 0.0),
            start=e.get("start", -1),
            end=e.get("end", -1),
        )
        for e in raw
    ]

    # Output
    if args.format == "json":
        result = PredictResult(request_id="cli", entities=entities, elapsed_ms=infer_ms)
        print(result.to_json())
    elif args.format == "tsv":
        print("text\tlabel\tscore\tstart\tend")
        for e in entities:
            print(f"{e.text}\t{e.label}\t{e.score:.4f}\t{e.start}\t{e.end}")
    else:
        for e in entities:
            print(f"  {e.label:12s}  {e.text:20s}  {e.score:.4f}")

    sys.stderr.write(f"[gliner-cli] {len(entities)} entities in {infer_ms:.0f}ms\n")
    sys.stderr.flush()


if __name__ == "__main__":
    main()

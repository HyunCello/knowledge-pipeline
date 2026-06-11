"""HyunCello NER — Korean Named Entity Recognition toolkit.

3-tier pipeline: GLiNER (zero-shot) → Kiwi (morpheme) → MeCab (fallback)

Both engines expose two faces:
  - CLI:  one-shot execution for debugging / scripting
  - Server: long-running HTTP daemon for production use
"""

__version__ = "0.1.0"

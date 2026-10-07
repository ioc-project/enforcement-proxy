"""Compatibility import for the shared application-owned activity publisher."""
import sys
import hosted_activity

sys.modules[__name__] = hosted_activity

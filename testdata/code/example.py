"""Example module."""
import os

MAX = 10


def top_level(a, b=2):
    return a + b


@decorator
def decorated(x) -> int:
    return x


class Animal:
    """An animal."""

    def __init__(self, name):
        self.name = name

    def speak(self):
        return "..."

    class Inner:
        def deep(self):
            pass


async def fetch(url):
    return url

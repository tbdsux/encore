import pytest


def pytest_configure(config: pytest.Config) -> None:
    config.addinivalue_line("markers", "accuracy: word sync on real songs (pytest -m accuracy)")


def pytest_collection_modifyitems(config: pytest.Config, items: list[pytest.Item]) -> None:
    """Runs the accuracy tests only when `-m` names them: they take minutes on the real models."""
    if "accuracy" in config.option.markexpr:
        return
    skip = pytest.mark.skip(reason="run with -m accuracy")
    for item in items:
        if "accuracy" in item.keywords:
            item.add_marker(skip)

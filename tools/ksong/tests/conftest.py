import pytest

# Tests that run only when `-m` names their marker: they take minutes, or reach the network.
OPT_IN = {
    "accuracy": "word sync on real songs (pytest -m accuracy)",
    "network": "against the live LRCLIB and YouTube (pytest -m network)",
}


def pytest_configure(config: pytest.Config) -> None:
    for marker, about in OPT_IN.items():
        config.addinivalue_line("markers", f"{marker}: {about}")


def pytest_collection_modifyitems(config: pytest.Config, items: list[pytest.Item]) -> None:
    for marker in OPT_IN:
        if marker in config.option.markexpr:
            continue
        skip = pytest.mark.skip(reason=f"run with -m {marker}")
        for item in items:
            if marker in item.keywords:
                item.add_marker(skip)

#!/usr/bin/env python3
"""Check converted GLBs for unused per-part vertices and optional geometry changes.

Usage: check_glb_vertices.py model.glb [more.glb ...]
       check_glb_vertices.py --compare original.glb compact.glb
"""
import hashlib
import json
import struct
import sys
from pathlib import Path

SIZES = {5120: 1, 5121: 1, 5122: 2, 5123: 2, 5125: 4, 5126: 4}
COMPONENTS = {"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}


def inspect(path, compact=True):
    raw = Path(path).read_bytes()
    assert raw[:4] == b"glTF" and struct.unpack_from("<I", raw, 4)[0] == 2, path
    assert struct.unpack_from("<I", raw, 8)[0] == len(raw), path
    json_size = struct.unpack_from("<I", raw, 12)[0]
    assert raw[16:20] == b"JSON", path
    doc = json.loads(raw[20:20 + json_size])
    binary_start = 28 + json_size
    assert raw[binary_start - 4:binary_start] == b"BIN\0", path
    binary = memoryview(raw)[binary_start:]

    def accessor(index):
        acc = doc["accessors"][index]
        view = doc["bufferViews"][acc["bufferView"]]
        width = SIZES[acc["componentType"]] * COMPONENTS[acc["type"]]
        stride = view.get("byteStride", width)
        offset = view.get("byteOffset", 0) + acc.get("byteOffset", 0)
        rows = [bytes(binary[offset + i * stride:offset + i * stride + width]) for i in range(acc["count"])]
        assert all(len(row) == width for row in rows), path
        return acc, rows

    geometry = []
    loaded = 0
    for mesh in doc["meshes"]:
        for primitive in mesh["primitives"]:
            index_acc, packed = accessor(primitive["indices"])
            encoding = {5121: "<B", 5123: "<H", 5125: "<I"}[index_acc["componentType"]]
            indices = [struct.unpack(encoding, row)[0] for row in packed]
            assert indices, path
            unique = len(set(indices))
            attributes = []
            for semantic, index in sorted(primitive["attributes"].items()):
                acc, values = accessor(index)
                assert max(indices) < len(values), (path, "out-of-range index")
                if compact:
                    assert len(values) == unique, (path, semantic, "unused vertices", len(values), unique)
                if semantic == "POSITION":
                    loaded += len(values)
                digest = hashlib.sha256()
                for i in indices:
                    digest.update(values[i])
                attributes.append((semantic, acc["componentType"], acc["type"], acc.get("normalized", False), digest.hexdigest()))
            geometry.append((primitive.get("mode", 4), len(indices), attributes))
    return loaded, geometry


def main():
    if sys.argv[1:2] == ["--compare"]:
        before, before_geometry = inspect(sys.argv[2], compact=False)
        after, after_geometry = inspect(sys.argv[3])
        assert before_geometry == after_geometry, "Indexed geometry or vertex attributes changed"
        print(f"Geometry preserved; loaded vertices {before:,} -> {after:,}")
    else:
        for filename in sys.argv[1:]:
            loaded, _ = inspect(filename)
            print(f"{filename}: compact, {loaded:,} loaded vertices")


if __name__ == "__main__":
    main()

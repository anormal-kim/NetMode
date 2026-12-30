#!/usr/bin/env python3
"""Build the Windows resource object (rsrc_windows_amd64.syso) for NetMode.

The Go toolchain automatically links ``*_GOOS_GOARCH.syso`` files placed next to
the package's Go sources. This script writes that COFF object without any
external tool (no windres, no rsrc.exe, no network access), embedding:

  * RT_ICON / RT_GROUP_ICON from installer/assets/NetMode.ico  (Explorer icon,
    taskbar, Alt-Tab, Start menu shortcut)
  * RT_VERSION  (File properties "Details" tab: product name, version, publisher)

The object matches what ``windres -O coff`` produces: a single ``.rsrc``
section, a section symbol, and one IMAGE_REL_AMD64_ADDR32NB relocation per
resource data entry so cmd/link can turn the section-relative offsets into
RVAs.

Usage:
    python3 installer/tools/make_syso.py \
        --ico installer/assets/NetMode.ico \
        --version v0.2.0 \
        --output core/cmd/netmode/rsrc_windows_amd64.syso

Requires: Python 3.9+ (standard library only).
"""

from __future__ import annotations

import argparse
import struct
from pathlib import Path

RT_ICON = 3
RT_GROUP_ICON = 14
RT_VERSION = 16

IMAGE_REL_AMD64_ADDR32NB = 0x0003


# --------------------------------------------------------------------------- #
# .ico parsing
# --------------------------------------------------------------------------- #
def parse_ico(path: Path) -> list[dict]:
    """Return the images in an .ico file: size, bytes, planes, bit count."""
    data = path.read_bytes()
    reserved, typ, count = struct.unpack_from("<HHH", data, 0)
    if reserved != 0 or typ != 1:
        raise SystemExit(f"{path}: not an .ico file")
    images = []
    for i in range(count):
        (w, h, colors, res, planes, bits, nbytes, offset) = struct.unpack_from(
            "<BBBBHHII", data, 6 + 16 * i
        )
        w = w or 256
        h = h or 256
        images.append(
            {
                "width": w,
                "height": h,
                "colors": colors,
                "planes": planes or 1,
                "bits": bits or 32,
                "data": data[offset : offset + nbytes],
            }
        )
    return images


def group_icon(images: list[dict], first_id: int) -> bytes:
    """GRPICONDIR blob that points at the RT_ICON ids starting at first_id."""
    out = struct.pack("<HHH", 0, 1, len(images))
    for i, img in enumerate(images):
        out += struct.pack(
            "<BBBBHHIH",
            img["width"] if img["width"] < 256 else 0,
            img["height"] if img["height"] < 256 else 0,
            img["colors"],
            0,
            img["planes"],
            img["bits"],
            len(img["data"]),
            first_id + i,
        )
    return out


# --------------------------------------------------------------------------- #
# VS_VERSIONINFO
# --------------------------------------------------------------------------- #
def _pad4(b: bytes) -> bytes:
    return b + b"\0" * ((4 - len(b) % 4) % 4)


def _vs_key(name: str) -> bytes:
    return name.encode("utf-16-le") + b"\0\0"


def _vs_block(key: str, value: bytes, value_len: int, wtype: int, children: list[bytes]) -> bytes:
    """Assemble a VS_VERSIONINFO style block (length-prefixed, 4-byte aligned)."""
    key_b = _vs_key(key)
    head = struct.pack("<HHH", 0, value_len, wtype) + key_b
    head = _pad4(head)
    body = head + value
    body = _pad4(body)
    body += b"".join(children)
    return struct.pack("<H", len(body)) + body[2:]


def _vs_string(key: str, value: str) -> bytes:
    val = value.encode("utf-16-le") + b"\0\0"
    return _vs_block(key, val, len(val) // 2, 1, [])


def version_info(version: str) -> bytes:
    parts = [p for p in version.lstrip("vV").split(".")]
    while len(parts) < 4:
        parts.append("0")
    nums = [int(p) for p in parts[:4]]
    ms = (nums[0] << 16) | nums[1]
    ls = (nums[2] << 16) | nums[3]
    fixed = struct.pack(
        "<13I",
        0xFEEF04BD,  # dwSignature
        0x00010000,  # dwStrucVersion
        ms,  # dwFileVersionMS
        ls,  # dwFileVersionLS
        ms,  # dwProductVersionMS
        ls,  # dwProductVersionLS
        0x3F,  # dwFileFlagsMask
        0x0,  # dwFileFlags (release)
        0x40004,  # dwFileOS = VOS_NT_WINDOWS32
        0x1,  # dwFileType = VFT_APP
        0x0,  # dwFileSubtype
        0x0,  # dwFileDateMS
        0x0,  # dwFileDateLS
    )
    strings = [
        _vs_string("CompanyName", "anormal-kim"),
        _vs_string("FileDescription", "NetMode network utility"),
        _vs_string("FileVersion", ".".join(str(n) for n in nums)),
        _vs_string("InternalName", "NetMode"),
        _vs_string("LegalCopyright", "MIT License"),
        _vs_string("OriginalFilename", "NetMode.exe"),
        _vs_string("ProductName", "NetMode"),
        _vs_string("ProductVersion", ".".join(str(n) for n in nums)),
    ]
    string_table = _vs_block("040904b0", b"", 0, 1, strings)
    string_file_info = _vs_block("StringFileInfo", b"", 0, 1, [string_table])
    translation = _vs_block("Translation", struct.pack("<HH", 0x0409, 0x04B0), 4, 0, [])
    var_file_info = _vs_block("VarFileInfo", b"", 0, 1, [translation])
    return _vs_block("VS_VERSION_INFO", fixed, len(fixed), 0, [string_file_info, var_file_info])


# --------------------------------------------------------------------------- #
# Resource directory tree
# --------------------------------------------------------------------------- #
class Leaf:
    def __init__(self, data: bytes, codepage: int = 0):
        self.data = data
        self.codepage = codepage


class Dir:
    def __init__(self, entries: dict[int, "Dir | Leaf"]):
        self.entries = dict(sorted(entries.items()))


def _dir_size(d: Dir) -> int:
    size = 16 + 8 * len(d.entries)
    for child in d.entries.values():
        if isinstance(child, Dir):
            size += _dir_size(child)
    return size


def _count_leaves(d: Dir) -> int:
    n = 0
    for child in d.entries.values():
        n += 1 if isinstance(child, Leaf) else _count_leaves(child)
    return n


def build_rsrc_section(root: Dir) -> tuple[bytes, list[int]]:
    """Serialise the resource tree. Returns (section bytes, reloc field offsets)."""
    n_leaves = _count_leaves(root)
    dir_len = _dir_size(root)
    blob = bytearray(dir_len + 16 * n_leaves)
    relocs: list[int] = []
    dir_offsets: dict[int, int] = {}

    # Pass 1: directories, depth-first, each right after its parent's entries.
    def layout_dirs(d: Dir, offset: int) -> None:
        dir_offsets[id(d)] = offset
        struct.pack_into("<IIHHHH", blob, offset, 0, 0, 0, 0, 0, len(d.entries))
        ent_off = offset + 16
        next_child = offset + 16 + 8 * len(d.entries)
        for name, child in d.entries.items():
            struct.pack_into("<I", blob, ent_off, name)
            if isinstance(child, Dir):
                struct.pack_into("<I", blob, ent_off + 4, next_child | 0x80000000)
                layout_dirs(child, next_child)
                next_child += _dir_size(child)
            ent_off += 8

    layout_dirs(root, 0)

    # Pass 2: data entries (16 bytes each) followed by 8-byte aligned payloads.
    entry_cursor = dir_len

    def layout_leaves(d: Dir) -> None:
        nonlocal entry_cursor
        dir_offset = dir_offsets[id(d)]
        ent_off = dir_offset + 16
        for _name, child in d.entries.items():
            if isinstance(child, Dir):
                layout_leaves(child)
            else:
                if len(blob) % 8:
                    blob.extend(b"\0" * (8 - len(blob) % 8))
                data = child.data
                payload_off = len(blob)
                blob.extend(data)
                entry_off = entry_cursor
                entry_cursor += 16
                struct.pack_into("<I", blob, ent_off + 4, entry_off)
                struct.pack_into(
                    "<IIII", blob, entry_off, payload_off, len(data), child.codepage, 0
                )
                relocs.append(entry_off)
            ent_off += 8

    layout_leaves(root)
    return bytes(blob), relocs


# --------------------------------------------------------------------------- #
# COFF object writer
# --------------------------------------------------------------------------- #
def build_coff(rsrc: bytes, relocs: list[int]) -> bytes:
    machine = 0x8664  # IMAGE_FILE_MACHINE_AMD64
    n_relocs = len(relocs)
    coff_header_size = 20
    section_header_size = 40
    data_offset = coff_header_size + section_header_size
    data_offset = (data_offset + 7) & ~7
    reloc_offset = data_offset + len(rsrc)
    reloc_offset = (reloc_offset + 3) & ~3
    sym_offset = reloc_offset + 10 * n_relocs
    n_syms = 2  # section symbol + aux section definition

    out = bytearray()
    # IMAGE_FILE_HEADER
    out += struct.pack(
        "<HHIIIHH",
        machine,
        1,  # NumberOfSections
        0,  # TimeDateStamp
        sym_offset,  # PointerToSymbolTable
        n_syms,  # NumberOfSymbols
        0,  # SizeOfOptionalHeader
        0,  # Characteristics
    )
    # IMAGE_SECTION_HEADER
    name = b".rsrc\0\0\0"
    out += name
    out += struct.pack(
        "<IIIIIIHHI",
        0,  # VirtualSize
        0,  # VirtualAddress
        len(rsrc),  # SizeOfRawData
        data_offset,  # PointerToRawData
        reloc_offset,  # PointerToRelocations
        0,  # PointerToLinenumbers
        n_relocs & 0xFFFF,  # NumberOfRelocations
        0,  # NumberOfLinenumbers
        0x40000040,  # CNT_INITIALIZED_DATA | MEM_READ
    )
    out += b"\0" * (data_offset - len(out))
    out += rsrc
    out += b"\0" * (reloc_offset - len(out))
    # Relocations: all target symbol index 0 (.rsrc section symbol)
    for off in relocs:
        out += struct.pack("<IIH", off, 0, IMAGE_REL_AMD64_ADDR32NB)
    out += b"\0" * (sym_offset - len(out))
    # Symbol 0: section symbol
    out += b".rsrc\0\0\0"
    out += struct.pack("<IhHBB", 0, 1, 0, 3, 1)  # Value, SectionNumber, Type, StorageClass, NumAux
    # Auxiliary section definition record (18 bytes)
    out += struct.pack(
        "<IHHIHBBH",
        len(rsrc),  # Length
        n_relocs,  # NumberOfRelocations
        0,  # NumberOfLinenumbers
        0,  # CheckSum
        0,  # Number
        0,  # Selection
        0,  # bReserved
        0,  # HighNumber
    )
    # pad aux to exactly 18 bytes
    sym_end = sym_offset + 36
    if len(out) < sym_end:
        out += b"\0" * (sym_end - len(out))
    # COFF string table (length prefix; 4 bytes means "empty table")
    out += struct.pack("<I", 4)
    return bytes(out)


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--ico", default="installer/assets/NetMode.ico")
    ap.add_argument("--version", default="v0.2.0")
    ap.add_argument("--output", default="core/cmd/netmode/rsrc_windows_amd64.syso")
    args = ap.parse_args()

    images = parse_ico(Path(args.ico))
    first_icon_id = 1
    icon_entries = {
        first_icon_id + i: Leaf(img["data"]) for i, img in enumerate(images)
    }
    grp = Leaf(group_icon(images, first_icon_id))
    ver = Leaf(version_info(args.version))

    root = Dir(
        {
            RT_ICON: Dir(icon_entries),
            RT_GROUP_ICON: Dir({1: grp}),
            RT_VERSION: Dir({1: ver}),
        }
    )
    rsrc, relocs = build_rsrc_section(root)
    syso = build_coff(rsrc, relocs)
    out = Path(args.output)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_bytes(syso)
    print(f"wrote {out} ({len(syso):,} bytes) - {len(images)} icon frames, {len(relocs)} data entries")


if __name__ == "__main__":
    main()

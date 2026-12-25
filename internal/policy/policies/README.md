# Kyverno policies

Unmodified copies from <https://github.com/kyverno/policies> at commit
`825e0e376350176a741a346699a35e54505a9c9e`, licensed under Apache-2.0 (see
`LICENSE`).

- `require-ro-rootfs.yaml` comes from `best-practices-vpol`.
- All others come from `pod-security-vpol`, the Pod Security Standards levels
  `baseline` and `restricted`.

They are made for the Kyverno version in `../kyverno.go`. Update both together.

Reports name the checksum of all files together. To get it from this directory:

```bash
(export LC_ALL=C; sha256sum *.yaml | sha256sum)
```

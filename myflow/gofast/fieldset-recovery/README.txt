2026-09-14: Recoverable artifacts after TestServeSensorColdStart overwrote
jsrun/debug/post0_input.json, post0_sensor.txt, post0_context.txt, and script.js.

original-post0_context.txt is the exact context string from the intact original
post1_input.json request. post1_* and post2_* are byte-for-byte copies of the
intact original debug files. No original copy of post0_input.json,
post0_sensor.txt, or the failed delivery script was found.

The service test now isolates its debug/runtime output in a temporary directory.
See ../FIELDSET_AUDIT.md for the established evidence and limits.

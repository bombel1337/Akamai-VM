try {
    if (((((g("document"))["createElement"])("span"))["style"]) !== undefined) {
        ((g("FN"))["setCv"])((5 * (((((g("FN"))["getCv"])()) % 1002234) + (1 * ("0x" + (((((g("FN"))["getCc"])())["substring"])(55, 58)))))))
    } else {
        ((g("FN"))["setCv"])(((((g("FN"))["getCv"])()) - 32))
        if (((g("FN"))["getCd"])()) {
            v0 = ((g("FN"))["getCd"])()
        } else {
            v1 = (((g("FN"))["getCd"])()) + "undef#"
        }
        ((g("FN"))["setCd"])(v1)
    }
    /* unknown op 249 */
} catch (err) {
    _zG = v0
    ((g("FN"))["setCv"])(((((g("FN"))["getCv"])()) - 32))
    if (((g("FN"))["getCd"])()) {
        v0 = ((g("FN"))["getCd"])()
    } else {
        v1 = (((g("FN"))["getCd"])()) + "err#"
    }
    ((g("FN"))["setCd"])(v1)
    /* unknown op 249 */
} finally {
    /* unknown op 249 */
}
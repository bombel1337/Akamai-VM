try {
    if (!((!((g("navigator")))))) {
        ((g("VT"))["setCv"])((2 * (((((((g("VT"))["getCv"])()) % 1004234) - 3) + (1 * ("0x" + (((((g("VT"))["getCc"])())["substring"])(48, 50))))) - (1 * ("0x" + (((((g("VT"))["getCc"])())["substring"])(50, 51)))))))
    } else {
        ((g("VT"))["setCv"])(((((g("VT"))["getCv"])()) - 11))
        if (((g("VT"))["getCd"])()) {
            v0 = ((g("VT"))["getCd"])()
        } else {
            v1 = (((g("VT"))["getCd"])()) + "undef#"
        }
        ((g("VT"))["setCd"])(v1)
    }
    /* unknown op 249 */
} catch (err) {
    _zB = v0
    ((g("VT"))["setCv"])(((((g("VT"))["getCv"])()) - 11))
    if (((g("VT"))["getCd"])()) {
        v0 = ((g("VT"))["getCd"])()
    } else {
        v1 = (((g("VT"))["getCd"])()) + "err#"
    }
    ((g("VT"))["setCd"])(v1)
    /* unknown op 249 */
} finally {
    /* unknown op 249 */
}
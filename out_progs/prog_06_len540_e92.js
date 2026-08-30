try {
    if (((g("document"))["removeChild"]) !== undefined) {
        ((g("N7"))["setCv"])((2 * (((((((g("N7"))["getCv"])()) % 1004234) - 3) + (1 * ("0x" + (((((g("N7"))["getCc"])())["substring"])(48, 50))))) - (1 * ("0x" + (((((g("N7"))["getCc"])())["substring"])(50, 51)))))))
    } else {
        ((g("N7"))["setCv"])(((((g("N7"))["getCv"])()) - 11))
        if (((g("N7"))["getCd"])()) {
            v0 = ((g("N7"))["getCd"])()
        } else {
            v1 = (((g("N7"))["getCd"])()) + "undef#"
        }
        ((g("N7"))["setCd"])(v1)
    }
    /* unknown op 135 */
} catch (err) {
    _Fr = v0
    ((g("N7"))["setCv"])(((((g("N7"))["getCv"])()) - 11))
    if (((g("N7"))["getCd"])()) {
        v0 = ((g("N7"))["getCd"])()
    } else {
        v1 = (((g("N7"))["getCd"])()) + "err#"
    }
    ((g("N7"))["setCd"])(v1)
    /* unknown op 135 */
} finally {
    /* unknown op 135 */
}
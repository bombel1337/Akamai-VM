try {
    if (((g("document"))["getElementsByTagName"]) !== undefined) {
        ((g("sC"))["setCv"])((6 * (((((((g("sC"))["getCv"])()) % 1001564) + (1 * ("0x" + (((((g("sC"))["getCc"])())["substring"])(34, 37))))) - (1 * (((((g("sC"))["getCgs"])())["slice"])(10, 11)))) + (1 * ("0x" + (((((g("sC"))["getCc"])())["substring"])(41, 42)))))))
    } else {
        ((g("sC"))["setCv"])(((((g("sC"))["getCv"])()) + 3232))
        if (((g("sC"))["getCd"])()) {
            v0 = ((g("sC"))["getCd"])()
        } else {
            v1 = (((g("sC"))["getCd"])()) + "undef#"
        }
        ((g("sC"))["setCd"])(v1)
    }
    /* unknown op 249 */
} catch (err) {
    _EF = v0
    ((g("sC"))["setCv"])(((((g("sC"))["getCv"])()) + 3232))
    if (((g("sC"))["getCd"])()) {
        v0 = ((g("sC"))["getCd"])()
    } else {
        v1 = (((g("sC"))["getCd"])()) + "err#"
    }
    ((g("sC"))["setCd"])(v1)
    /* unknown op 249 */
} finally {
    /* unknown op 249 */
}
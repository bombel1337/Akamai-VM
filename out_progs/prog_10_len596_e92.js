try {
    if (((g("window"))["setInterval"]) !== undefined) {
        ((g("In"))["setCv"])((4 * (((((g("In"))["getCv"])()) % 1551234) + (11 * ((((33 - (1 * ("0x" + (((((g("In"))["getCc"])())["substring"])(42, 43))))) + 11) + (1 * ("0x" + (((((g("In"))["getCc"])())["substring"])(51, 52))))) + (1 * (((((g("In"))["getCgs"])())["slice"])(10, 11))))))))
    } else {
        ((g("In"))["setCv"])(((((g("In"))["getCv"])()) * 875))
        if (((g("In"))["getCd"])()) {
            v0 = ((g("In"))["getCd"])()
        } else {
            v1 = (((g("In"))["getCd"])()) + "undef#"
        }
        ((g("In"))["setCd"])(v1)
    }
    /* unknown op 135 */
} catch (err) {
    _wI = v0
    ((g("In"))["setCv"])(((((g("In"))["getCv"])()) * 875))
    if (((g("In"))["getCd"])()) {
        v0 = ((g("In"))["getCd"])()
    } else {
        v1 = (((g("In"))["getCd"])()) + "err#"
    }
    ((g("In"))["setCd"])(v1)
    /* unknown op 135 */
} finally {
    /* unknown op 135 */
}
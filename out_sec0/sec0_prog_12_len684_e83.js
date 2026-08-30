try {
    if (((g("document"))["removeChild"]) !== undefined) {
        ((g("SG"))["setCv"])((3 * ((((((((g("SG"))["getCv"])()) % 1001534) * 111) + (1 * ("0x" + (((((g("SG"))["getCc"])())["substring"])(9, 11))))) - (1 * ("0x" + (((((g("SG"))["getCc"])())["substring"])(35, 37))))) + (((((1 * (((((g("SG"))["getCgs"])())["slice"])(10, 11))) * 1) * (((((g("SG"))["getCgs"])())["slice"])(10, 11))) * 1) * (((((g("SG"))["getCgs"])())["slice"])(10, 11))))))
    } else {
        ((g("SG"))["setCv"])(((((g("SG"))["getCv"])()) * 749))
        if (((g("SG"))["getCd"])()) {
            v0 = ((g("SG"))["getCd"])()
        } else {
            v1 = (((g("SG"))["getCd"])()) + "undef#"
        }
        ((g("SG"))["setCd"])(v1)
    }
    /* unknown op 249 */
} catch (err) {
    _l8 = v0
    ((g("SG"))["setCv"])(((((g("SG"))["getCv"])()) * 749))
    if (((g("SG"))["getCd"])()) {
        v0 = ((g("SG"))["getCd"])()
    } else {
        v1 = (((g("SG"))["getCd"])()) + "err#"
    }
    ((g("SG"))["setCd"])(v1)
    /* unknown op 249 */
} finally {
    /* unknown op 249 */
}
try {
    if ((g("MouseEvent")) !== undefined) {
        ((g("AX"))["setCv"])((((((g("AX"))["getCv"])()) % 1001290) * (2 * ((11 - (1 * ("0x" + (((((g("AX"))["getCc"])())["substring"])(13, 15))))) + (1 * (((((g("AX"))["getCgs"])())["slice"])(10, 11)))))))
    } else {
        ((g("AX"))["setCv"])(((((g("AX"))["getCv"])()) * 842))
        if (((g("AX"))["getCd"])()) {
            v0 = ((g("AX"))["getCd"])()
        } else {
            v1 = (((g("AX"))["getCd"])()) + "undef#"
        }
        ((g("AX"))["setCd"])(v1)
    }
    /* unknown op 249 */
} catch (err) {
    _Ep = v0
    ((g("AX"))["setCv"])(((((g("AX"))["getCv"])()) * 842))
    if (((g("AX"))["getCd"])()) {
        v0 = ((g("AX"))["getCd"])()
    } else {
        v1 = (((g("AX"))["getCd"])()) + "err#"
    }
    ((g("AX"))["setCd"])(v1)
    /* unknown op 249 */
} finally {
    /* unknown op 249 */
}
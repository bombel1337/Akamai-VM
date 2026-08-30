try {
    if (((g("window"))["setTimeout"]) !== undefined) {
        ((g("VG"))["setCv"])((4 * (((((((g("VG"))["getCv"])()) % 1351234) + (1 * ("0x" + (((((g("VG"))["getCc"])())["substring"])(42, 43))))) + 6) + (((1 * (((((g("VG"))["getCgs"])())["slice"])(10, 11))) * 1) * (((((g("VG"))["getCgs"])())["slice"])(10, 11))))))
    } else {
        ((g("VG"))["setCv"])(((((g("VG"))["getCv"])()) - 32))
        if (((g("VG"))["getCd"])()) {
            v0 = ((g("VG"))["getCd"])()
        } else {
            v1 = (((g("VG"))["getCd"])()) + "undef#"
        }
        ((g("VG"))["setCd"])(v1)
    }
    /* unknown op 135 */
} catch (err) {
    _zJ = v0
    ((g("VG"))["setCv"])(((((g("VG"))["getCv"])()) - 32))
    if (((g("VG"))["getCd"])()) {
        v0 = ((g("VG"))["getCd"])()
    } else {
        v1 = (((g("VG"))["getCd"])()) + "err#"
    }
    ((g("VG"))["setCd"])(v1)
    /* unknown op 135 */
} finally {
    /* unknown op 135 */
}
try {
    if ((g("Number")) !== undefined) {
        ((g("ns"))["setCv"])((2 * (((((g("ns"))["getCv"])()) % 1001232) - (13 * ((37 - (17 * 434)) + (1 * ("0x" + (((((g("ns"))["getCc"])())["substring"])(54, 55)))))))))
    } else {
        ((g("ns"))["setCv"])(((((g("ns"))["getCv"])()) - 982))
        if (((g("ns"))["getCd"])()) {
            v0 = ((g("ns"))["getCd"])()
        } else {
            v1 = (((g("ns"))["getCd"])()) + "undef#"
        }
        ((g("ns"))["setCd"])(v1)
    }
    /* unknown op 135 */
} catch (err) {
    _ZK = v0
    ((g("ns"))["setCv"])(((((g("ns"))["getCv"])()) - 982))
    if (((g("ns"))["getCd"])()) {
        v0 = ((g("ns"))["getCd"])()
    } else {
        v1 = (((g("ns"))["getCd"])()) + "err#"
    }
    ((g("ns"))["setCd"])(v1)
    /* unknown op 135 */
} finally {
    /* unknown op 135 */
}
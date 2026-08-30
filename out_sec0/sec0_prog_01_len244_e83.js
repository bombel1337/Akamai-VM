function _bG() {
    v-1 = []
    try {
        _GX = undefined
        v0 = /*op 238*/
        v0[(g("GX"))] = v0
        v0 = !((!((g("navigator")))))
        if (v0) {
            v-1 = g("navigator")
            v-1 = v-1["appCodeName"]
            v-1 = !(v-1)
            v-1 = !(v-1)
        }
        v-1 = v0 && v-1
        if (v-1) {
            if (!((!((g("navigator")))))) {
                v0 = ((g("navigator"))["appCodeName"]) !== "Mozilla"
            }
            v0 = v1 && v0
            v0[(g("GX"))] = v0
        }
        v1 = ((g("GX"))["toString"])()
        /* unknown op 249 */
    } catch (err) {
        _v9 = v0
        /* unknown op 249 */
    } finally {
        /* unknown op 249 */
    }
    /* unknown op 249 */
}
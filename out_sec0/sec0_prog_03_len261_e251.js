_Wp = undefined
_qX = undefined
v0 = (g("r8"))[(g("pC"))]
v0[(g("Wp"))] = v0
v0 = ((g("Nh"))["signals"])[(g("Wp"))]
v0[(g("qX"))] = v0
if (g("qX")) {
    _I8 = 0
    while ((g("I8")) < ((g("qX"))["length"])) {
        _xC = undefined
        v0 = ((g("qX"))["charCodeAt"])((g("I8")))
        v0[(g("xC"))] = v0
        v0 = (g("xC")) >= 32
        if (v0) {
            v-1 = 126
            v-1 = (g("xC")) <= v-1
        }
        v-1 = v0 && v-1
        if (v-1) {
            v0 = ((((g("UX")) << 5) - (g("UX"))) % 1234567) + (g("xC"))
            v0[(g("UX"))] = v0
        }
        v0 = g("I8")
        v1 = /*op 204*/
    }
}
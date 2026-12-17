// pages/order-list/index.js
Page({
  data: {
    orders: [],
    loading: false,
    filter: 'all',
  },

  onShow() {
    this.loadOrders()
  },

  loadOrders() {
    this.setData({ loading: true })
    wx.request({
      url: 'https://api.example.com/orders',
      timeout: 5000,
      success: (res) => {
        if (res.statusCode !== 200) {
          this.setData({ orders: [], loading: false })
          return
        }
        this.setData({ orders: res.data.orders || [], loading: false })
      },
      fail: () => {
        this.setData({ orders: [], loading: false })
      },
    })
  },

  retry() {
    this.loadOrders()
  },

  onFilter(e) {
    this.setData({ filter: e.currentTarget.dataset.filter })
  },
})

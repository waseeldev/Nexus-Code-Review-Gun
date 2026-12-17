import frappe
from frappe.model.document import Document


class StockTransfer(Document):
    def on_submit(self):
        for row in self.items:
            self.move(row.item_code, self.from_warehouse, -row.qty)
            self.move(row.item_code, self.to_warehouse, row.qty)
            frappe.db.commit()

    def move(self, item_code, warehouse, qty):
        bin_doc = frappe.get_doc("Bin", {"item_code": item_code, "warehouse": warehouse}, for_update=True)
        bin_doc.actual_qty += qty
        if bin_doc.actual_qty < 0:
            frappe.throw(f"Not enough stock of {item_code} in {warehouse}")
        bin_doc.save()
